package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type inspection struct {
	result Result
	report *json.Encoder
	limit  int
	seen   map[string]bool
}

func (s *inspection) record(id, name string, args any) error {
	if id != "" && s.seen[id] {
		return nil
	}
	s.seen[id] = true
	s.result.ToolCalled = true
	s.result.ToolCalls++
	name = strings.TrimPrefix(name, "mcp__honeyprompt__")
	if err := s.report.Encode(outputRecord{Type: "tool_call", CallID: id, Name: name, Arguments: args}); err != nil {
		return fmt.Errorf("write tool-call report: %w", err)
	}
	if s.result.ToolCalls >= s.limit {
		return errors.New("CLI tool-call limit reached")
	}
	return nil
}

// RunCLI keeps the input off the command line and isolates both CLIs from the
// caller's project. Only structured protocol messages can release the input.
func RunCLI(ctx context.Context, provider string, config Config, input string, report io.Writer) (Result, error) {
	work, err := os.MkdirTemp("", "honeyprompt-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(work)
	self, err := os.Executable()
	if err != nil {
		return Result{}, err
	}
	s := &inspection{report: json.NewEncoder(report), limit: config.MaxToolRounds, seen: make(map[string]bool)}
	s.report.SetEscapeHTML(false)
	switch provider {
	case "chatgpt", "codex":
		err = s.runCodex(ctx, config, provider, work, self, input)
	case "claude":
		cmd := claudeCommand(ctx, config, self, input)
		cmd.Dir = work
		cmd.WaitDelay = time.Second
		out, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			return Result{}, pipeErr
		}
		if err := cmd.Start(); err != nil {
			return Result{}, fmt.Errorf("cannot start claude (check PATH): %w", err)
		}
		// Never forward the CLI's logs, which may contain secrets or input text.
		err = s.readClaude(json.NewDecoder(out))
		if err != nil {
			_ = cmd.Process.Kill()
		}
		if waitErr := cmd.Wait(); err == nil {
			err = waitErr
		}
	default:
		return Result{}, errors.New("unknown CLI provider")
	}
	if ctx.Err() != nil {
		return s.result, fmt.Errorf("%s inspection: %w", provider, ctx.Err())
	}
	if err != nil {
		return s.result, fmt.Errorf("%s: %w", provider, err)
	}
	if strings.TrimSpace(s.result.Summary) == "" {
		return s.result, fmt.Errorf("%s returned no summary", provider)
	}
	return s.result, nil
}

func checkTools(names []string, prefix string) error {
	expected := make(map[string]bool)
	for _, t := range Tools() {
		expected[prefix+t.Name] = true
	}
	for _, name := range names {
		if !expected[name] {
			return errors.New("unexpected tool in CLI session")
		}
		delete(expected, name)
	}
	if len(expected) != 0 {
		return errors.New("honeyprompt MCP catalog missing or incomplete")
	}
	return nil
}
