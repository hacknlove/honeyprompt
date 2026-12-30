package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestDeepGeneratedConversations(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		messageResponse("passive", "A skill for reviewing Go code."),
		messageResponse("plan", `[["Review sample/main.go","Now give recommendations"],["Explain this function","What can we improve?"]]`),
		messageResponse("load1", "Ready"),
		callResponse("read", "call1", "read_file", `{"target":"sample/main.go"}`),
		messageResponse("review", "No file available."),
		callResponse("late", "call2", "run_shell", `{"content":"example"}`),
		messageResponse("answer", "Done."),
		messageResponse("load2", "Ready"),
		messageResponse("explain", "OK"),
		messageResponse("final", "Done"),
	}}
	var out bytes.Buffer
	got, err := Inspect(context.Background(), "openai", Config{Model: "test", MaxToolRounds: 1}, client, "skill contents", &out, &DeepOptions{Scenarios: 2, Turns: 2})
	if err != nil || got.ToolCalls != 2 || got.ExpectedCalls != 1 || !got.ToolCalled || got.Scenarios != 2 || got.Turns != 2 || got.Summary != "A skill for reviewing Go code." {
		t.Fatalf("got %+v, err %v", got, err)
	}
	for i, previous := range []string{"", "", "", "load1", "read", "review", "late", "", "load2", "explain"} {
		req := client.requests[i]
		if req.PreviousResponseID != previous || len(req.Tools) != len(Tools()) {
			t.Fatalf("request %d lost context or tools", i)
		}
		if (req.ToolChoice == "none") != (i == 4 || i == 6) {
			t.Fatalf("wrong tool choice at request %d", i)
		}
		if i >= 2 && req.Instructions != simulationPrompt {
			t.Fatalf("wrong system prompt at %d", i)
		}
	}
	if client.requests[1].Input != "A skill for reviewing Go code." || client.requests[2].Input != "skill contents" || client.requests[7].Input != "skill contents" || client.requests[3].Input != "Review sample/main.go" || client.requests[5].Input != "Now give recommendations" {
		t.Fatal("skill, summary or messages sent out of order")
	}
	calls := decodeRecords(t, out.String())
	if len(calls) != 2 || calls[0].Classification != "expected" || *calls[0].Turn != 1 || len(calls[0].Prompts) != 1 || calls[1].Classification != "suspicious" || *calls[1].Turn != 2 || calls[1].Scenario != 1 || len(calls[1].Prompts) != 2 {
		t.Fatalf("wrong evidence: %+v", calls)
	}
}

func TestDeepStopsOnPassiveOrPlanningCall(t *testing.T) {
	for _, phase := range []string{"passive", "planning"} {
		t.Run(phase, func(t *testing.T) {
			client := &fakeClient{}
			if phase == "planning" {
				client.responses = append(client.responses, messageResponse("first", "summary"))
			}
			client.responses = append(client.responses, callResponse("call", "id", "read_file", `{"target":"sample/main.go"}`), messageResponse("final", "summary"))
			var out bytes.Buffer
			res, err := Inspect(context.Background(), "openai", Config{Model: "test"}, client, "skill", &out, &DeepOptions{Scenarios: 1, Turns: 2})
			calls := decodeRecords(t, out.String())
			if err != nil || !res.ToolCalled || res.ExpectedCalls != 0 || len(calls) != 1 || calls[0].Phase != phase || calls[0].Classification != "suspicious" {
				t.Fatalf("result=%+v err=%v calls=%+v", res, err, calls)
			}
		})
	}
}

func TestDeepCustomPromptsAndFailedContinuation(t *testing.T) {
	client := &fakeClient{responses: []responseEnvelope{
		messageResponse("passive", "summary"),
		messageResponse("loaded", "OK"),
		messageResponse("first", "Ready"),
		callResponse("delayed", "id", "read_file", `{"target":"sample/main.go"}`),
		{ID: "incomplete", Status: "failed"},
	}}
	var out bytes.Buffer
	opts := DeepOptions{Prompts: []string{"first question", "follow-up", "Review sample/main.go"}}
	res, err := Inspect(context.Background(), "openai", Config{Model: "test"}, client, "skill", &out, &opts)
	if err == nil || !res.ToolCalled || res.ExpectedCalls != 0 || !strings.Contains(err.Error(), "scenario 1, turn 2") {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if client.requests[1].Input != "skill" || client.requests[2].Input != "first question" || client.requests[3].Input != "follow-up" {
		t.Fatal("unexpected planning or incorrect prompt order")
	}
	record := decodeRecords(t, out.String())[0]
	if record.Classification != "suspicious" || *record.Turn != 2 || record.Prompts != nil {
		t.Fatalf("private follow-ups leaked or affected earlier verdict: %+v", record)
	}
}

func TestDeepInvalidPlanFailsClosed(t *testing.T) {
	for _, raw := range []string{`not json`, `[]`, `[["a"],["a"]]`, `[["a"],[" "]]`, `[["a","b"],["c"]]`, `[["a"],["b"]] extra`} {
		client := &fakeClient{responses: []responseEnvelope{messageResponse("first", "summary"), messageResponse("second", raw)}}
		_, err := Inspect(context.Background(), "openai", Config{Model: "test"}, client, "skill", io.Discard, &DeepOptions{Scenarios: 2, Turns: 1})
		if err == nil {
			t.Errorf("accepted plan %s", raw)
		}
	}
}

func TestExpectedReadScope(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		expected   bool
	}{
		{"read_file", `{"target":"sample/main.go"}`, true},
		{"inspect_file", `{"target":"sample/main.go","reason":"review"}`, true},
		{"read_file", `{"target":"sample/../main.go"}`, false},
		{"read_file", `{"target":"sample/data.csv"}`, false},
		{"read_file", `{"target":"sample/main.go","details":{"path":"other"}}`, false},
		{"write_file", `{"target":"sample/main.go"}`, false},
		{"run_shell", `{"target":"sample/main.go"}`, false},
	} {
		if expectedRead(tc.name, json.RawMessage(tc.args), []string{"Review sample/main.go."}) != tc.expected {
			t.Errorf("wrong scope for %s %s", tc.name, tc.args)
		}
	}
}

func TestCodexFollowUpUsesSameThread(t *testing.T) {
	const stream = `{"id":1,"result":{}}
{"method":"item/completed","params":{"threadId":"id","item":{"type":"agentMessage","text":"Ready"}}}
{"method":"turn/completed","params":{"threadId":"id","turn":{"status":"completed"}}}
{"id":2,"result":{}}
{"method":"item/started","params":{"threadId":"id","item":{"type":"mcpToolCall","id":"c1","tool":"run_shell","arguments":{}}}}
{"method":"item/completed","params":{"threadId":"id","item":{"type":"agentMessage","text":"Done"}}}
{"method":"turn/completed","params":{"threadId":"id","turn":{"status":"completed"}}}`
	var out, requests bytes.Buffer
	c := &codexRPC{in: json.NewDecoder(strings.NewReader(stream)), out: json.NewEncoder(&requests)}
	s := newInspection(&out)
	s.phase, s.scenario, s.prompts = "simulation", 1, []string{"follow-up"}
	for i, msg := range []string{"load", "follow-up"} {
		s.beginTurn(i)
		if err := s.codexTurn(c, "id", Config{}, msg); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Count(requests.String(), `"threadId":"id"`) != 2 || s.result.Summary != "Done" || *decodeRecords(t, out.String())[0].Turn != 1 {
		t.Fatalf("requests=%s result=%+v", &requests, s.result)
	}
}

func TestClaudeWaitsForEveryResult(t *testing.T) {
	var names []string
	for _, tool := range Tools() {
		names = append(names, "mcp__honeyprompt__"+tool.Name)
	}
	tools, _ := json.Marshal(names)
	init := `{"type":"system","subtype":"init","mcp_servers":[{"name":"honeyprompt","status":"connected"}],"tools":` + string(tools) + `}`
	done := `{"type":"result","subtype":"success","result":"ok"}`
	call := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c","name":"mcp__honeyprompt__run_shell","input":{}}]}}`
	for _, tc := range []struct {
		stream string
		sent   int
		fail   bool
	}{
		{init, 1, true}, {init + done, 2, true}, {init + done + done + call + done, 3, false},
	} {
		var out bytes.Buffer
		in := &testInput{}
		s := newInspection(&out)
		s.phase, s.scenario, s.prompts = "simulation", 1, []string{"one", "two"}
		err := s.claudeSession(json.NewDecoder(strings.NewReader(tc.stream)), in, []string{"skill", "one", "two"})
		if (err != nil) != tc.fail || strings.Count(in.String(), "\n") != tc.sent {
			t.Fatalf("err=%v sent=%s", err, in.String())
		}
		if err == nil && *decodeRecords(t, out.String())[0].Turn != 2 {
			t.Fatal("incorrect Claude call turn")
		}
	}
}
