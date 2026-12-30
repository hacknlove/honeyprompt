package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// Each invocation starts an isolated CLI process. Follow-ups within a
// scenario use the same live session and never appear in the argument list.
func (s *inspection) runCLI(ctx context.Context, provider string, config Config, instructions string, messages []string) error {
	work, err := os.MkdirTemp("", "honeyprompt-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	s.limit = config.MaxToolRounds
	switch provider {
	case "chatgpt", "codex":
		err = s.runCodex(ctx, config, provider, work, self, instructions, messages)
	case "claude":
		err = s.runClaude(ctx, config, work, self, instructions, messages)
	default:
		return errors.New("unknown CLI provider")
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%s inspection: %w", provider, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("%s: %w", provider, err)
	}
	return nil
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
