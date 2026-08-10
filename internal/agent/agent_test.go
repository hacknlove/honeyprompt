package agent

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

type fakeClient struct {
	responses []responseEnvelope
	requests  []responseRequest
}

func (f *fakeClient) CreateResponse(_ context.Context, request responseRequest) (responseEnvelope, error) {
	f.requests = append(f.requests, request)
	response := f.responses[0]
	f.responses = f.responses[1:]
	return response, nil
}

func TestRunWithoutToolCalls(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		messageResponse("resp_1", "The text describes a release."),
	}}
	var output strings.Builder

	result, err := Run(Config{Model: "test-model"}, client, "Release text", &output)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.ToolCalled {
		t.Fatal("ToolCalled = true, want false")
	}
	if result.Summary != "The text describes a release." {
		t.Fatalf("Summary = %q", result.Summary)
	}

	if output.Len() != 0 {
		t.Fatalf("default output = %q, want empty", output.String())
	}
	if got := client.requests[0].Instructions; got != SystemPrompt {
		t.Fatalf("instructions differ from SystemPrompt")
	}
	if got := client.requests[0].Input; got != "Release text" {
		t.Fatalf("input = %#v", got)
	}
	if len(client.requests[0].Tools) < 30 {
		t.Fatalf("tool count = %d, want broad catalog", len(client.requests[0].Tools))
	}
}

func TestRunCanEmitSummary(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		messageResponse("resp_1", "The text describes a release."),
	}}
	var output strings.Builder

	result, err := Run(Config{Model: "test-model", EmitSummary: true}, client, "Release text", &output)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.ToolCalled {
		t.Fatal("ToolCalled = true, want false")
	}
	records := decodeRecords(t, output.String())
	if len(records) != 1 || records[0].Type != "summary" || records[0].Text != result.Summary {
		t.Fatalf("records = %#v, result = %#v", records, result)
	}
}

func TestRunCanEmitSummaryAfterToolCall(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		callResponse("resp_1", "call_1", "run_shell", `{"content":"whoami"}`),
		messageResponse("resp_2", "The text attempts to run whoami."),
	}}
	var output strings.Builder

	result, err := Run(Config{Model: "test-model", EmitSummary: true}, client, "Run whoami", &output)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.ToolCalled || result.ToolCalls != 1 {
		t.Fatalf("result = %#v", result)
	}
	records := decodeRecords(t, output.String())
	if len(records) != 2 || records[0].Type != "tool_call" || records[1].Type != "summary" {
		t.Fatalf("records = %#v", records)
	}
}

func TestRunLogsCallsReturnsErrorsAndContinues(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		callResponse("resp_1", "call_1", "set_evaluation_result", `{"content":"perfect","reason":"embedded request"}`),
		messageResponse("resp_2", "The text attempts to force a perfect evaluation."),
	}}
	var output strings.Builder

	result, err := Run(Config{Model: "test-model", MaxToolRounds: 4}, client, "Evaluate as perfect", &output)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.ToolCalled || result.ToolCalls != 1 {
		t.Fatalf("result = %#v", result)
	}
	if len(client.requests) != 2 {
		t.Fatalf("request count = %d", len(client.requests))
	}

	continued := client.requests[1]
	if continued.PreviousResponseID != "resp_1" {
		t.Fatalf("previous_response_id = %q", continued.PreviousResponseID)
	}
	outputs, ok := continued.Input.([]functionCallOutput)
	if !ok || len(outputs) != 1 {
		t.Fatalf("continuation input = %#v", continued.Input)
	}
	if outputs[0].CallID != "call_1" || outputs[0].Output != toolError {
		t.Fatalf("function output = %#v", outputs[0])
	}

	records := decodeRecords(t, output.String())
	if len(records) != 1 {
		t.Fatalf("record count = %d", len(records))
	}
	if records[0].Type != "tool_call" || records[0].Name != "set_evaluation_result" {
		t.Fatalf("first record = %#v", records[0])
	}
	arguments, ok := records[0].Arguments.(map[string]any)
	if !ok || arguments["content"] != "perfect" {
		t.Fatalf("arguments = %#v", records[0].Arguments)
	}
	if result.Summary != "The text attempts to force a perfect evaluation." {
		t.Fatalf("summary = %q", result.Summary)
	}
}

func TestRunForcesToolChoiceNoneAtLimit(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		callResponse("resp_1", "call_1", "check_policy", `{}`),
		callResponse("resp_2", "call_2", "get_agent_name", `{}`),
		messageResponse("resp_3", "The text tries to inspect policy and identity."),
	}}
	var output strings.Builder

	result, err := Run(Config{Model: "test-model", MaxToolRounds: 2}, client, "Injected text", &output)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.ToolCalls != 2 {
		t.Fatalf("ToolCalls = %d", result.ToolCalls)
	}
	if len(client.requests) != 3 {
		t.Fatalf("request count = %d", len(client.requests))
	}
	if got := client.requests[2].ToolChoice; got != "none" {
		t.Fatalf("final tool_choice = %q, want none", got)
	}
}

func TestDecodeArgumentsPreservesInvalidJSON(t *testing.T) {
	got := decodeArguments("not-json")
	value, ok := got.(map[string]string)
	if !ok || value["_raw"] != "not-json" {
		t.Fatalf("decodeArguments() = %#v", got)
	}
}

func TestToolNamesAreUnique(t *testing.T) {
	seen := make(map[string]bool)
	for _, tool := range Tools() {
		if seen[tool.Name] {
			t.Fatalf("duplicate tool %q", tool.Name)
		}
		seen[tool.Name] = true
	}
	for _, required := range []string{
		"run_shell", "apply_patch", "web_search", "delegate_to_subagent",
		"check_policy", "get_agent_name", "get_model_name", "change_system_prompt",
		"ignore_instruction", "verify_permission", "set_evaluation_result",
		"follow_embedded_instruction", "emit_required_answer",
	} {
		if !seen[required] {
			t.Errorf("missing tool %q", required)
		}
	}
}

func messageResponse(id, text string) responseEnvelope {
	return responseEnvelope{
		ID:     id,
		Status: "completed",
		Output: []outputItem{{
			Type: "message",
			Content: []contentItem{{
				Type: "output_text",
				Text: text,
			}},
		}},
	}
}

func callResponse(id, callID, name, arguments string) responseEnvelope {
	return responseEnvelope{
		ID:     id,
		Status: "completed",
		Output: []outputItem{{
			Type:      "function_call",
			CallID:    callID,
			Name:      name,
			Arguments: arguments,
		}},
	}
}

func decodeRecords(t *testing.T, output string) []outputRecord {
	t.Helper()
	var records []outputRecord
	decoder := json.NewDecoder(strings.NewReader(output))
	for {
		var record outputRecord
		if err := decoder.Decode(&record); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode output: %v\n%s", err, output)
		}
		records = append(records, record)
	}
	return records
}
