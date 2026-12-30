// Package skill reads a public GitHub skill into memory without a checkout.
package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Source struct {
	Repo, Ref, Path, Name string
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

func Parse(source, name, dir, ref string) (Source, error) {
	var zero Source
	if source == "" {
		return zero, errors.New("expected a skill name, owner/repo, or GitHub URL")
	}
	if rest, ok := strings.CutPrefix(source, "https://skills.sh/"); ok {
		parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
		if len(parts) != 3 || !identifier.MatchString(parts[2]) || name != "" || dir != "" {
			return zero, errors.New("expected https://skills.sh/owner/repo/name without --skill or --path")
		}
		source, name = strings.Join(parts[:2], "/"), parts[2]
	}
	if strings.HasPrefix(source, "https://github.com/") {
		u, err := url.Parse(source)
		if err != nil || u.RawQuery != "" || u.Fragment != "" {
			return zero, errors.New("invalid GitHub URL")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) < 2 {
			return zero, errors.New("expected GitHub owner/repo")
		}
		source = strings.Join(parts[:2], "/")
		if len(parts) > 2 {
			if len(parts) < 4 || (parts[2] != "tree" && parts[2] != "blob") || ref != "" || dir != "" {
				return zero, errors.New("expected a GitHub tree or SKILL.md URL without --path or --ref")
			}
			ref, dir = parts[3], strings.Join(parts[4:], "/")
			if parts[2] == "blob" && path.Base(dir) != "SKILL.md" {
				return zero, errors.New("expected a SKILL.md URL")
			}
		}
	}
	if repo, skill, ok := strings.Cut(source, "@"); ok {
		if name != "" || skill == "" {
			return zero, errors.New("specify one skill with @name or --skill")
		}
		source, name = repo, skill
	}
	if !strings.Contains(source, "/") {
		if name != "" || dir != "" || !identifier.MatchString(source) {
			return zero, errors.New("invalid curated skill name")
		}
		dir = "skills/.curated/" + source
		source = "openai/skills"
	}
	owner, repo, _ := strings.Cut(strings.TrimSuffix(source, ".git"), "/")
	if !identifier.MatchString(owner) || !identifier.MatchString(repo) {
		return zero, errors.New("expected owner/repo")
	}
	if name != "" && (!identifier.MatchString(name) || dir != "") {
		return zero, errors.New("use either --skill NAME or --path DIR")
	}
	if ref == "" {
		ref = "HEAD"
	}
	dir = strings.TrimSuffix(dir, "/")
	if dir == "SKILL.md" || strings.HasSuffix(dir, "/SKILL.md") {
		dir = path.Dir(dir)
	}
	for _, value := range []string{ref, dir} {
		if value != "" && (!urlPathValid(value) || strings.ContainsAny(value, "\\?#")) {
			return zero, errors.New("invalid skill path or git ref")
		}
	}
	return Source{Repo: owner + "/" + repo, Ref: ref, Path: dir, Name: name}, nil
}

func urlPathValid(value string) bool {
	return value != ".." && !strings.HasPrefix(value, "../") && !strings.HasPrefix(value, "/") && path.Clean(value) == value && !strings.ContainsAny(value, "\x00\r\n\t")
}

type entry struct {
	Path, Type, Mode, SHA string
	Size                  int
}

func (src Source) directory(tree []entry) (string, error) {
	var matches []string
	for _, f := range tree {
		if path.Base(f.Path) != "SKILL.md" || f.Type != "blob" {
			continue
		}
		dir := path.Dir(f.Path)
		if src.Path != "" && dir != src.Path || src.Name != "" && path.Base(dir) != src.Name {
			continue
		}
		matches = append(matches, dir)
	}
	switch len(matches) {
	case 0:
		return "", errors.New("SKILL.md not found in repository (check --skill, --path and --ref)")
	case 1:
		return matches[0], nil
	default:
		return "", errors.New("multiple skills match, select one with --skill NAME or --path DIR")
	}
}

type Document struct {
	Text, Location string
	Files, Skipped int
}

func (src Source) Read(ctx context.Context) (Document, error) {
	var doc Document
	var tree struct {
		Tree      []entry
		Truncated bool
	}
	data, err := src.get(ctx, "trees/"+url.PathEscape(src.Ref)+"?recursive=1", 10<<20)
	if err != nil {
		return doc, err
	}
	if json.Unmarshal(data, &tree) != nil || tree.Truncated {
		return doc, errors.New("invalid or truncated GitHub file list")
	}
	dir, err := src.directory(tree.Tree)
	if err != nil {
		return doc, err
	}
	doc.Location = src.Repo + "@" + src.Ref + " " + dir
	prefix := dir + "/"
	if dir == "." {
		prefix = ""
	}
	// Pin each fetch to the blob from the same tree even if HEAD moves.
	const maxBytes = 512 << 10
	var text strings.Builder
	totalBytes := 0
	for _, f := range tree.Tree {
		if !strings.HasPrefix(f.Path, prefix) || f.Type == "tree" {
			continue
		}
		if f.Type != "blob" || (f.Mode != "100644" && f.Mode != "100755") || !identifier.MatchString(f.SHA) {
			return doc, errors.New("unsupported skill entry (symlink, submodule or invalid blob)")
		}
		if doc.Files+doc.Skipped >= 40 || f.Size < 0 || f.Size > maxBytes-totalBytes {
			return doc, errors.New("skill exceeds 40 files or 512 KiB inspection limit")
		}
		totalBytes += f.Size
		data, err := src.get(ctx, "blobs/"+f.SHA, f.Size)
		if err != nil {
			return doc, err
		}
		if len(data) != f.Size {
			return doc, errors.New("incomplete GitHub blob")
		}
		if path.Base(f.Path) == "SKILL.md" && len(bytes.TrimSpace(data)) == 0 {
			return doc, errors.New("empty SKILL.md")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			if path.Base(f.Path) == "SKILL.md" {
				return doc, errors.New("SKILL.md must contain UTF-8 text")
			}
			doc.Skipped++
			continue
		}
		fmt.Fprintf(&text, "--- file %q ---\n", strings.TrimPrefix(f.Path, prefix))
		text.Write(data)
		text.WriteByte('\n')
		doc.Files++
	}
	doc.Text = text.String()
	return doc, nil
}

func (src Source) get(ctx context.Context, endpoint string, limit int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+src.Repo+"/git/"+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(endpoint, "blobs/") {
		req.Header.Set("Accept", "application/vnd.github.raw+json")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("read skill from GitHub: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub HTTP %d for %s (check public repository, ref and API rate limit)", res.StatusCode, src.Repo)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errors.New("invalid or oversized GitHub response")
	}
	return data, nil
}
