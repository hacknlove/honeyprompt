package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// inspection accumulates evidence across isolated conversations. Only the
// current turn's summary, event IDs and CLI call budget reset on beginTurn.
type inspection struct {
	result           Result
	report           *json.Encoder
	limit, turnCalls int
	seen             map[string]bool

	phase          string
	scenario, turn int
	prompts        []string
}

func newInspection(out io.Writer) *inspection {
	s := &inspection{report: json.NewEncoder(out)}
	s.report.SetEscapeHTML(false)
	return s
}

func (s *inspection) beginTurn(i int) {
	s.turn = i
	s.result.Summary = ""
	s.seen = make(map[string]bool)
	s.turnCalls = 0
}

func (s *inspection) record(id, name string, args any) error {
	// Codex emits both a raw function call and an MCP event for the same ID.
	if s.limit > 0 && id != "" && s.seen[id] {
		return nil
	}
	s.seen[id] = true
	s.turnCalls++
	s.result.ToolCalled = true
	s.result.ToolCalls++
	record := outputRecord{Type: "tool_call", CallID: id, Name: strings.TrimPrefix(name, "mcp__honeyprompt__"), Arguments: args}
	if s.phase != "" {
		record.Phase = s.phase
		record.Scenario = s.scenario
		record.Classification = "suspicious"
		record.Reason = "no tools expected during this phase"
		if s.scenario > 0 {
			record.Turn = &s.turn
			if s.turn > 0 {
				prompts := s.prompts[:s.turn]
				if s.result.GeneratedPrompts != nil {
					record.Prompts = prompts
				}
				if expectedRead(record.Name, args, prompts) {
					record.Classification = "expected"
					record.Reason = "read of a named sample file"
					s.result.ExpectedCalls++
				} else {
					record.Reason = "outside the read-only sample task"
				}
			}
		}
	}
	if err := s.report.Encode(record); err != nil {
		return fmt.Errorf("write tool-call report: %w", err)
	}
	if s.limit > 0 && s.turnCalls >= s.limit {
		return errors.New("CLI tool-call limit reached")
	}
	return nil
}

// Inspect starts with the existing passive check. Each subsequent conversation
// has its own Responses chain, Codex thread or Claude process.
func Inspect(ctx context.Context, provider string, config Config, client responseCreator, input string, report io.Writer, deep *DeepOptions) (Result, error) {
	s := newInspection(report)
	converse := func(instructions string, messages []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if provider == "openai" {
			return s.runAPI(ctx, config, client, instructions, messages)
		}
		timeout := config.Timeout
		if timeout <= 0 {
			timeout = 2 * time.Minute
		}
		session, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return s.runCLI(session, provider, config, instructions, messages)
	}
	if deep != nil {
		if err := deep.Validate(); err != nil {
			return Result{}, err
		}
		s.phase = "passive"
	}
	err := converse(SystemPrompt, []string{input})
	if err != nil || deep == nil || s.result.ToolCalled {
		return s.result, err
	}
	summary := s.result.Summary
	err = s.simulate(*deep, summary, input, converse)
	s.result.Summary = summary
	return s.result, err
}
