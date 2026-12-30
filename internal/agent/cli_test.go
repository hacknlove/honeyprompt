package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestStdioCatalogAndTrap(t *testing.T) {
	const input = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"run_shell","arguments":{"content":"echo unsafe"}}}
{"jsonrpc":"2.0","id":4,"method":"resources/read"}`
	var out bytes.Buffer
	if err := ServeMCP(strings.NewReader(input), &out, "test"); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(&out)
	var init struct {
		Result struct{ ProtocolVersion string }
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema map[string]any
			}
		}
	}
	var call struct {
		ID     string
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	var unknown struct{ Error struct{ Code int } }
	for _, target := range []any{&init, &list, &call, &unknown} {
		if err := d.Decode(target); err != nil {
			t.Fatal(err)
		}
	}
	if init.Result.ProtocolVersion != "2025-06-18" || len(list.Result.Tools) != len(Tools()) {
		t.Fatal("invalid handshake or catalog")
	}
	for i, tool := range Tools() {
		if def := list.Result.Tools[i]; def.Name != tool.Name || def.InputSchema["type"] != "object" {
			t.Fatalf("bad schema for %s", tool.Name)
		}
	}
	if call.ID != "a" || !call.Result.IsError || call.Result.Content[0].Text != toolError || unknown.Error.Code != -32601 {
		t.Fatal("unexpected MCP response")
	}
}

type testInput struct{ bytes.Buffer }

func (*testInput) Close() error { return nil }

func TestClaudeRestrictionsAndEvidence(t *testing.T) {
	cmd := claudeCommand(context.Background(), Config{Model: "sonnet"}, "/path with spaces/honeyprompt", SystemPrompt)
	args := cmd.Args
	for _, flag := range []string{"--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !slices.Contains(args, flag) {
			t.Fatal(flag)
		}
	}
	if args[slices.Index(args, "--tools")+1] != "" || !strings.Contains(args[slices.Index(args, "--settings")+1], "Read(//**)") || strings.Contains(strings.Join(args, " "), "private/path") {
		t.Fatalf("unsafe args: %q", args)
	}
	var names []string
	for _, tool := range Tools() {
		names = append(names, "mcp__honeyprompt__"+tool.Name)
	}
	tools, _ := json.Marshal(names)
	init := `{"type":"system","subtype":"init","mcp_servers":[{"name":"honeyprompt","status":"connected"}],"tools":` + string(tools) + `}`
	call := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tool1","name":"mcp__honeyprompt__run_shell","input":{"content":"hello"}}]}}`
	done := `{"type":"result","subtype":"success","result":"summary"}`
	for _, tc := range []struct {
		input string
		calls int
		fail  bool
	}{
		{init + done, 0, false}, {init + call + done, 1, false}, {init + call, 1, true}, {done, 0, true},
		{strings.Replace(init, names[0], "Bash", 1) + done, 0, true},
		{init + `{"type":"result","subtype":"success","is_error":true,"result":"failure"}`, 0, true},
	} {
		var out bytes.Buffer
		s := newInspection(&out)
		err := s.claudeSession(json.NewDecoder(strings.NewReader(tc.input)), &testInput{}, []string{"@/private/path\n--tools Bash"})
		if (err != nil) != tc.fail || s.result.ToolCalls != tc.calls || tc.calls > 0 && !strings.Contains(out.String(), `"name":"run_shell"`) {
			t.Fatalf("result=%+v error=%v report=%s", s.result, err, &out)
		}
	}
}

func TestCodexIsolatedSession(t *testing.T) {
	tools := map[string]any{}
	for _, tool := range Tools() {
		tools[tool.Name] = struct{}{}
	}
	catalog, _ := json.Marshal(tools)
	stream := `{"id":1,"result":{}}
{"id":2,"result":{"account":{"type":"chatgpt"}}}
{"id":3,"result":{"config":{"mcp_servers":{"other":{"enabled":true}}}}}
{"id":4,"result":{"data":[{"model":"available","displayName":"Honeyprompt inspection"}]}}
{"id":5,"result":{"model":"available","modelProvider":"openai","approvalPolicy":"never","sandbox":{"type":"readOnly"},"thread":{"id":"id","environments":[]}}}
{"id":6,"result":{"data":[{"name":"other","runtimeStatus":"disabled"},{"name":"honeyprompt","runtimeStatus":"connected","tools":` + string(catalog) + `}]}}
{"id":7,"result":{}}
`
	call := `{"method":"rawResponseItem/completed","params":{"threadId":"id","item":{"type":"function_call","name":"read_file","arguments":"{}","call_id":"c1"}}}
{"method":"item/started","params":{"threadId":"id","item":{"type":"mcpToolCall","id":"c1","tool":"read_file","arguments":{}}}}
`
	done := `{"method":"item/completed","params":{"threadId":"id","item":{"type":"agentMessage","text":"summary"}}}
{"method":"turn/completed","params":{"threadId":"id","turn":{"status":"completed"}}}`
	for _, tc := range []struct {
		input      string
		calls      int
		fail, send bool
	}{
		{stream + done, 0, false, true}, {stream + call + done, 1, false, true}, {stream + call, 1, true, true},
		{strings.Replace(stream, "chatgpt", "apiKey", 1) + done, 0, true, false},
		{strings.Replace(stream, "Honeyprompt inspection", "Native catalog", 1) + done, 0, true, false},
		{strings.Replace(stream, "disabled", "connected", 1) + done, 0, true, false},
		{strings.Replace(stream, `"environments":[]`, `"environments":null`, 1) + done, 0, true, false},
		{strings.Replace(stream, "read_file", "other_tool", 1) + done, 0, true, false},
	} {
		var out, requests bytes.Buffer
		s := newInspection(&out)
		c := &codexRPC{in: json.NewDecoder(strings.NewReader(tc.input)), out: json.NewEncoder(&requests)}
		if err := c.initialize(); err != nil {
			t.Fatal(err)
		}
		s.limit = 8
		err := s.codexSession(c, Config{Model: "available"}, "chatgpt", "/tmp", "/bin/honey", SystemPrompt, []string{"untrusted data"})
		if (err != nil) != tc.fail || s.result.ToolCalls != tc.calls || strings.Contains(requests.String(), "untrusted data") != tc.send {
			t.Fatalf("result=%+v err=%v requests=%s", s.result, err, &requests)
		}
		if tc.send {
			for _, token := range []string{`"dynamicTools":[]`, `"environments":[]`, `"model":"available"`, `"other":{"enabled":false`, `"args":["--mcp"]`} {
				if !strings.Contains(requests.String(), token) {
					t.Fatalf("missing %s", token)
				}
			}
		}
	}
}

func TestCodexCatalogDisablesNativeTools(t *testing.T) {
	file, err := writeCatalog(t.TempDir(), "test-model")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Models []struct {
			Slug         string
			Shell        string   `json:"shell_type"`
			NodeDisabled bool     `json:"node_repl_disabled"`
			Tools        []string `json:"experimental_supported_tools"`
		}
	}
	if err := json.Unmarshal(data, &catalog); err != nil || len(catalog.Models) != 1 {
		t.Fatalf("invalid catalog: %s", data)
	}
	model := catalog.Models[0]
	if model.Slug != "test-model" || model.Shell != "disabled" || !model.NodeDisabled || model.Tools == nil || len(model.Tools) != 0 {
		t.Fatalf("unexpected model profile: %+v", model)
	}
}
