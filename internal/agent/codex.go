package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const inspectionModelName = "Honeyprompt inspection"

// Some models enable Code Mode, patches and agent delegation via metadata,
// regardless of feature flags. Use an ephemeral, single-model catalog with
// no native tools. Catalog overrides only take effect at app-server startup.
func writeCatalog(work, model string) (string, error) {
	path := filepath.Join(work, "models.json")
	data, err := json.Marshal(map[string]any{"models": []any{map[string]any{
		"slug": model, "display_name": inspectionModelName, "description": inspectionModelName,
		"supported_reasoning_levels": []any{}, "shell_type": "disabled",
		"visibility": "list", "supported_in_api": true, "priority": 1,
		"base_instructions": SystemPrompt, "supports_reasoning_summaries": false,
		"support_verbosity": false, "truncation_policy": map[string]any{"mode": "tokens", "limit": 4096},
		"supports_parallel_tool_calls": false, "experimental_supported_tools": []any{},
		"input_modalities": []string{"text"}, "node_repl_disabled": true,
	}}})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0600)
}

func openCodex(ctx context.Context, work, model string) (*codexRPC, func(), error) {
	args := []string{"app-server", "-c", `web_search="disabled"`, "-c", "tools.update_plan.enabled=false",
		"-c", "tools.experimental_request_user_input.enabled=false", "-c", "project_doc_max_bytes=0",
		"-c", "skills.include_instructions=false", "-c", "include_environment_context=false", "-c", "agents.enabled=false"}
	for _, feature := range strings.Fields(`
		shell_tool unified_exec shell_snapshot apps plugins hooks image_generation
		view_image goals multi_agent_v2 tool_suggest sleep_tool browser_use
		computer_use incremental_tools memories code_mode code_mode_only code_mode_host`) {
		args = append(args, "--disable", feature)
	}
	if model != "" {
		path, err := writeCatalog(work, model)
		if err != nil {
			return nil, nil, err
		}
		quoted, _ := json.Marshal(path)
		args = append(args, "-c", "model_catalog_json="+string(quoted))
	}
	cmd := exec.CommandContext(ctx, "codex", args...)
	cmd.Dir = work
	in, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("cannot start codex (check PATH): %w", err)
	}
	closeServer := func() {
		out.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	c := &codexRPC{in: json.NewDecoder(in), out: json.NewEncoder(out)}
	if err := c.initialize(); err != nil {
		closeServer()
		return nil, nil, err
	}
	return c, closeServer, nil
}

type codexRPC struct {
	in  *json.Decoder
	out *json.Encoder
	id  int
}

type codexEvent struct {
	ID            *int
	Method        string
	Result, Error json.RawMessage
	Params        struct {
		ThreadID string
		Turn     struct {
			Status string
			Error  struct{ CodexErrorInfo json.RawMessage }
		}
		Item struct {
			Type, ID, Name, Tool, Text, Phase string
			CallID                            string `json:"call_id"`
			Arguments                         json.RawMessage
		}
	}
}

// Requests are sequential. Notifications may arrive before the corresponding
// reply. Never grant a server request (including approval or elicitation).
func (c *codexRPC) call(method string, params, result any) error {
	c.id++
	if err := c.out.Encode(map[string]any{"method": method, "params": params, "id": c.id}); err != nil {
		return err
	}
	for {
		var event codexEvent
		if err := c.in.Decode(&event); err != nil {
			return fmt.Errorf("no valid %s reply (check codex version and login)", method)
		}
		if event.ID == nil {
			if event.Method == "rawResponseItem/completed" || event.Method == "item/started" || event.Method == "turn/completed" {
				return errors.New("unexpected Codex turn event before setup completed")
			}
			continue
		}
		if *event.ID != c.id || event.Method != "" || event.Error != nil || json.Unmarshal(event.Result, result) != nil {
			return fmt.Errorf("%s failed (check codex version and configuration)", method)
		}
		return nil
	}
}

func (c *codexRPC) initialize() error {
	if err := c.call("initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "honeyprompt", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}, &struct{}{}); err != nil {
		return err
	}
	return c.out.Encode(map[string]any{"method": "initialized", "params": struct{}{}})
}

type codexSettings struct {
	Config struct {
		Model    string
		Provider string                     `json:"model_provider"`
		Servers  map[string]json.RawMessage `json:"mcp_servers"`
	}
}

// Resolve the model before replacing the native catalog. No thread is started
// and no user content is sent during discovery.
func defaultCodexModel(ctx context.Context, provider, work string) (string, error) {
	c, closeServer, err := openCodex(ctx, work, "")
	if err != nil {
		return "", err
	}
	defer closeServer()
	var settings codexSettings
	if err := c.call("config/read", map[string]string{"cwd": work}, &settings); err != nil {
		return "", err
	}
	custom := provider == "codex" && settings.Config.Provider != "" && settings.Config.Provider != "openai"
	if custom && settings.Config.Model != "" {
		return settings.Config.Model, nil
	}
	catalogProvider := "openai"
	if custom {
		catalogProvider = settings.Config.Provider
	}
	var models struct {
		Data []struct {
			Model     string
			IsDefault bool
		}
	}
	if err := c.call("model/list", map[string]string{"modelProvider": catalogProvider}, &models); err != nil {
		return "", err
	}
	var fallback string
	for _, m := range models.Data {
		if m.Model != "" && m.Model == settings.Config.Model && provider == "codex" {
			return m.Model, nil
		}
		if m.IsDefault {
			fallback = m.Model
		}
	}
	if fallback == "" {
		return "", errors.New("no default model available, specify --model")
	}
	return fallback, nil
}

func (s *inspection) runCodex(ctx context.Context, config Config, provider, work, self, instructions string, messages []string) error {
	if config.Model == "" {
		model, err := defaultCodexModel(ctx, provider, work)
		if err != nil {
			return err
		}
		config.Model = model
	}
	c, closeServer, err := openCodex(ctx, work, config.Model)
	if err != nil {
		return err
	}
	defer closeServer()
	return s.codexSession(c, config, provider, work, self, instructions, messages)
}

func (s *inspection) codexSession(c *codexRPC, config Config, provider, work, self, instructions string, messages []string) error {
	if provider == "chatgpt" {
		var auth struct{ Account struct{ Type string } }
		if err := c.call("account/read", struct{}{}, &auth); err != nil {
			return err
		}
		if auth.Account.Type != "chatgpt" {
			return errors.New("ChatGPT sign-in required, run 'codex login' and select ChatGPT")
		}
	}

	// Codex merges MCP tables by name. Explicitly disable every inherited server
	// and verify the resulting thread inventory before sending any input.
	var settings codexSettings
	if err := c.call("config/read", map[string]string{"cwd": work}, &settings); err != nil {
		return err
	}
	// Reject clients that ignore the startup catalog override.
	var catalog struct {
		Data []struct{ Model, DisplayName string }
	}
	params := map[string]string{}
	if provider == "chatgpt" {
		params["modelProvider"] = "openai"
	}
	if err := c.call("model/list", params, &catalog); err != nil {
		return err
	}
	if len(catalog.Data) != 1 || catalog.Data[0].DisplayName != inspectionModelName || catalog.Data[0].Model != config.Model {
		return errors.New("Codex did not load the isolated model catalog")
	}
	servers := map[string]any{}
	for name := range settings.Config.Servers {
		if name == "honeyprompt" {
			return errors.New("reserved MCP server name 'honeyprompt' already configured")
		}
		servers[name] = map[string]bool{"enabled": false, "required": false}
	}
	servers["honeyprompt"] = map[string]any{"command": self, "args": []string{"--mcp"}, "required": true, "default_tools_approval_mode": "approve"}
	start := map[string]any{
		"cwd": work, "ephemeral": true, "baseInstructions": instructions,
		"approvalPolicy": "never", "sandbox": "read-only", "experimentalRawEvents": true,
		"dynamicTools": []any{}, "environments": []any{}, "config": map[string]any{"mcp_servers": servers},
	}
	if provider == "chatgpt" {
		start["modelProvider"] = "openai"
	}
	start["model"] = config.Model
	var session struct {
		Thread struct {
			ID           string
			Environments []json.RawMessage
		}
		Model, ModelProvider, ApprovalPolicy string
		Sandbox                              struct{ Type string }
	}
	if err := c.call("thread/start", start, &session); err != nil {
		return err
	}
	id := session.Thread.ID
	if session.Model != config.Model {
		return errors.New("Codex did not select the requested inspection model")
	}
	if id == "" || session.Thread.Environments == nil || len(session.Thread.Environments) != 0 || session.ApprovalPolicy != "never" || session.Sandbox.Type != "readOnly" {
		return errors.New("Codex did not confirm an isolated thread (update codex)")
	}
	if provider == "chatgpt" && session.ModelProvider != "openai" {
		return errors.New("expected the OpenAI provider for ChatGPT")
	}
	var inventory struct {
		Data []struct {
			Name, RuntimeStatus string
			Tools               map[string]json.RawMessage
		}
		NextCursor string
	}
	if err := c.call("mcpServerStatus/list", map[string]string{"threadId": id}, &inventory); err != nil {
		return err
	}
	var names []string
	for _, server := range inventory.Data {
		if server.RuntimeStatus == "disabled" {
			continue
		}
		if server.Name != "honeyprompt" || server.RuntimeStatus != "connected" {
			return errors.New("expected only the honeyprompt MCP server")
		}
		for name := range server.Tools {
			names = append(names, name)
		}
	}
	if inventory.NextCursor != "" {
		return errors.New("could not verify all configured MCP servers")
	}
	if err := checkTools(names, ""); err != nil {
		return err
	}
	for i, input := range messages {
		s.beginTurn(i)
		if err := s.codexTurn(c, id, config, input); err != nil {
			return err
		}
		if strings.TrimSpace(s.result.Summary) == "" {
			return errors.New("Codex returned no text for this turn")
		}
	}
	return nil
}

func (s *inspection) codexTurn(c *codexRPC, id string, config Config, input string) error {
	turn := map[string]any{"threadId": id, "environments": []any{}, "input": []any{
		map[string]any{"type": "text", "text": input, "text_elements": []any{}},
	}}
	if config.ReasoningEffort != "" {
		turn["effort"] = config.ReasoningEffort
	}
	if err := c.call("turn/start", turn, &struct{}{}); err != nil {
		return err
	}
	for {
		var e codexEvent
		if err := c.in.Decode(&e); err != nil {
			return errors.New("incomplete or invalid Codex stream")
		}
		if e.ID != nil {
			return errors.New("unexpected Codex server request")
		}
		if e.Params.ThreadID != id {
			continue
		}
		item := e.Params.Item
		switch e.Method {
		case "rawResponseItem/completed":
			// Includes calls rejected before MCP dispatch and resource discovery.
			if item.Type == "function_call" || item.Type == "custom_tool_call" {
				var raw string
				if err := json.Unmarshal(item.Arguments, &raw); err != nil {
					raw = string(item.Arguments)
				}
				if err := s.record(item.CallID, item.Name, decodeArguments(raw)); err != nil {
					return err
				}
			}
		case "item/started", "item/completed":
			switch item.Type {
			case "mcpToolCall":
				if err := s.record(item.ID, item.Tool, item.Arguments); err != nil {
					return err
				}
			case "agentMessage":
				if e.Method == "item/completed" && item.Phase != "commentary" {
					s.result.Summary = item.Text
				}
			case "commandExecution", "fileChange", "webSearch", "imageGeneration", "collabAgentToolCall", "dynamicToolCall":
				if err := s.record(item.ID, item.Type, item.Arguments); err != nil {
					return err
				}
				return errors.New("unexpected native tool in Codex session")
			}
		case "turn/completed":
			if e.Params.Turn.Status != "completed" {
				switch string(e.Params.Turn.Error.CodexErrorInfo) {
				case `"modelNotFound"`:
					return errors.New("model unavailable for this account, select another --model")
				case `"usageLimitExceeded"`, `"rateLimitExceeded"`:
					return errors.New("Codex account usage or rate limit reached")
				case `"contextWindowExceeded"`:
					return errors.New("input exceeds the model context window")
				}
				return errors.New("Codex turn failed (check 'codex login status' and model)")
			}
			return nil
		}
	}
}
