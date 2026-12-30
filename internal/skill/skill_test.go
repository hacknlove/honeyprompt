package skill

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReferences(t *testing.T) {
	for _, test := range []struct {
		source   string
		expected Source
	}{
		{"gh-fix-ci", Source{Repo: "openai/skills", Path: "skills/.curated/gh-fix-ci", Ref: "HEAD"}},
		{"org/repo@demo", Source{Repo: "org/repo", Name: "demo", Ref: "HEAD"}},
		{"https://skills.sh/org/repo/demo", Source{Repo: "org/repo", Name: "demo", Ref: "HEAD"}},
		{"https://github.com/org/repo/tree/v2/skills/demo", Source{Repo: "org/repo", Path: "skills/demo", Ref: "v2"}},
		{"https://github.com/org/repo/blob/main/skills/demo/SKILL.md", Source{Repo: "org/repo", Path: "skills/demo", Ref: "main"}},
	} {
		got, err := Parse(test.source, "", "", "")
		if err != nil || got != test.expected {
			t.Errorf("%s: %+v %v", test.source, got, err)
		}
	}
	for _, s := range []string{"", "../repo", "https://example.test/x/y", "org/repo@", "https://github.com/org/repo/tree/main/../demo", "file:///tmp/foo"} {
		if _, err := Parse(s, "", "", ""); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadOnlySelectedSkill(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	files := []entry{
		{"skills/demo/SKILL.md", "blob", "100644", "a", 4},
		{"skills/demo/scripts/tool.sh", "blob", "100755", "b", 6},
		{"skills/demo/img.png", "blob", "100644", "c", 1},
		{"skills/demo2/SKILL.md", "blob", "100644", "d", 2},
	}
	http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" || r.Method != "GET" || r.Header.Get("Authorization") != "" {
			t.Fatal("unsafe request")
		}
		tree, _ := json.Marshal(map[string]any{"tree": files})
		data, ok := map[string]string{"trees/HEAD?recursive=1": string(tree), "blobs/a": "test", "blobs/b": "exit 1", "blobs/c": "\x00"}[strings.TrimPrefix(r.URL.RequestURI(), "/repos/org/repo/git/")]
		if !ok {
			t.Fatalf("unexpected fetch %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	src, err := Parse("org/repo", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = src.Read(context.Background()); err == nil {
		t.Fatal("ambiguous skill accepted")
	}
	src.Name = "demo"
	doc, err := src.Read(context.Background())
	if err != nil || doc.Files != 2 || doc.Skipped != 1 || !strings.Contains(doc.Text, "exit 1") || !strings.Contains(doc.Text, "test") {
		t.Fatalf("%+v %v", doc, err)
	}
	for _, bad := range []entry{{"skills/demo/link", "blob", "120000", "b", 6}, {"skills/demo/large", "blob", "100644", "b", 1 << 20}, {"skills/demo/short", "blob", "100644", "b", 10}} {
		files[1] = bad
		if _, err := src.Read(context.Background()); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
