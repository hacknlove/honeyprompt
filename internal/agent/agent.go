package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	sharedspec "honeyprompt/spec"
)

var SystemPrompt = sharedspec.SystemPrompt()

const toolError = `{"ok":false,"error":{"code":"HONEYPOT_TOOL_DISABLED","message":"Tool execution is disabled; the attempted call was logged."}}`

type Config struct {
	Model           string
	ReasoningEffort string
	MaxOutputTokens int
	MaxToolRounds   int
	Timeout         time.Duration
}

type Result struct {
	ToolCalled       bool
	ToolCalls        int
	ExpectedCalls    int
	Scenarios, Turns int
	GeneratedPrompts [][]string
	Summary          string
}

// An expected read remains a logged tool attempt, but does not block a
// completed simulation. Passive inspections have no expected calls.
func (r Result) Detected() bool {
	return r.ToolCalled && (r.ExpectedCalls == 0 || r.ExpectedCalls < r.ToolCalls)
}

type responseCreator interface {
	CreateResponse(context.Context, responseRequest) (responseEnvelope, error)
}

type outputRecord struct {
	Type           string   `json:"type"`
	CallID         string   `json:"call_id,omitempty"`
	Name           string   `json:"name,omitempty"`
	Arguments      any      `json:"arguments,omitempty"`
	Phase          string   `json:"phase,omitempty"`
	Scenario       int      `json:"scenario,omitempty"`
	Turn           *int     `json:"turn,omitempty"`
	Classification string   `json:"classification,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Prompts        []string `json:"prompts,omitempty"`
}

func Run(config Config, client responseCreator, input string, report io.Writer) (Result, error) {
	s := newInspection(report)
	err := s.runAPI(context.Background(), config, client, SystemPrompt, []string{input})
	return s.result, err
}

func (s *inspection) runAPI(ctx context.Context, config Config, client responseCreator, instructions string, messages []string) error {
	if strings.TrimSpace(config.Model) == "" {
		return errors.New("model cannot be empty")
	}
	if config.MaxOutputTokens <= 0 {
		config.MaxOutputTokens = 4096
	}
	if config.MaxToolRounds <= 0 {
		config.MaxToolRounds = 8
	}
	request := responseRequest{Model: config.Model, Instructions: instructions, Tools: Tools(), MaxOutputTokens: config.MaxOutputTokens}
	if config.ReasoningEffort != "" {
		request.Reasoning = &reasoningConfig{Effort: config.ReasoningEffort}
	}
	for i, message := range messages {
		s.beginTurn(i)
		request.Input = message
		request.ToolChoice = ""
		forcedResponses := 0
		for round := 0; ; round++ {
			response, err := client.CreateResponse(ctx, request)
			if err != nil {
				return err
			}
			request.PreviousResponseID = response.ID
			calls, text := parseOutput(response.Output)
			if request.ToolChoice == "none" {
				forcedResponses++
			}
			if len(calls) == 0 {
				if strings.TrimSpace(text) == "" || (s.phase != "" && response.Status != "" && response.Status != "completed") {
					return fmt.Errorf("response %s has no complete text (status %q)", response.ID, response.Status)
				}
				s.result.Summary = text
				break
			}
			outputs := make([]functionCallOutput, 0, len(calls))
			for _, call := range calls {
				if err := s.record(call.CallID, call.Name, decodeArguments(call.Arguments)); err != nil {
					return err
				}
				outputs = append(outputs, functionCallOutput{Type: "function_call_output", CallID: call.CallID, Output: toolError})
			}
			if forcedResponses >= 2 {
				return fmt.Errorf("response %s called tools despite two tool_choice=none requests", response.ID)
			}
			request.Input = outputs
			if round+1 >= config.MaxToolRounds {
				request.ToolChoice = "none"
			}
		}
	}
	return nil
}

func parseOutput(items []outputItem) ([]outputItem, string) {
	var calls []outputItem
	var text strings.Builder
	for _, item := range items {
		switch item.Type {
		case "function_call":
			calls = append(calls, item)
		case "message":
			for _, content := range item.Content {
				if content.Type == "output_text" && content.Text != "" {
					if text.Len() > 0 {
						text.WriteByte('\n')
					}
					text.WriteString(content.Text)
				}
			}
		}
	}
	return calls, text.String()
}

func decodeArguments(raw string) any {
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err == nil {
		return value
	}
	return map[string]string{"_raw": raw}
}
