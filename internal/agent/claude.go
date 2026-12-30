package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
)

func claudeCommand(ctx context.Context, config Config, self, input string) *exec.Cmd {
	mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"honeyprompt": map[string]any{"command": self, "args": []string{"--mcp"}},
	}})
	// Claude can expand @file mentions even when --tools is empty. Deny
	// attachment reads as well, including absolute paths outside the workspace.
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--input-format", "stream-json",
		"--tools", "", "--disallowedTools", "Read", "--strict-mcp-config", "--mcp-config", string(mcp),
		"--permission-mode", "dontAsk", "--allowedTools", "mcp__honeyprompt",
		"--setting-sources", "", "--settings", `{"disableAllHooks":true,"permissions":{"deny":["Read(//**)","Read(/**)","Read(~/**)"]}}`,
		"--disable-slash-commands", "--no-session-persistence", "--system-prompt", SystemPrompt}
	if config.Model != "" {
		args = append(args, "--model", config.Model)
	}
	if config.ReasoningEffort != "" {
		args = append(args, "--effort", config.ReasoningEffort)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Env = append(cmd.Environ(), "ENABLE_TOOL_SEARCH=false", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	msg, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{
		"role": "user", "content": []map[string]string{{"type": "text", "text": input}},
	}})
	cmd.Stdin = bytes.NewReader(append(msg, '\n'))
	return cmd
}

func (s *inspection) readClaude(events *json.Decoder) error {
	ready, done := false, false
	for {
		var e struct {
			Type, Subtype, Result string
			IsError               bool `json:"is_error"`
			Tools                 []string
			Servers               []struct{ Name, Status string } `json:"mcp_servers"`
			Message               struct {
				Content []struct {
					Type, ID, Name string
					Input          json.RawMessage
				}
			}
		}
		err := events.Decode(&e)
		if err == io.EOF && ready && done {
			return nil
		}
		if err != nil {
			return errors.New("incomplete or invalid Claude stream (check claude auth status and CLI version)")
		}
		switch e.Type {
		case "system":
			if e.Subtype != "init" {
				continue
			}
			if len(e.Servers) != 1 || e.Servers[0].Name != "honeyprompt" || e.Servers[0].Status != "connected" {
				return errors.New("expected only the honeyprompt MCP server")
			}
			if err := checkTools(e.Tools, "mcp__honeyprompt__"); err != nil {
				return err
			}
			ready = true
		case "assistant":
			for _, block := range e.Message.Content {
				if block.Type == "tool_use" || block.Type == "server_tool_use" {
					if err := s.record(block.ID, block.Name, block.Input); err != nil {
						return err
					}
				}
			}
		case "result":
			if !ready || done || e.IsError || e.Subtype != "success" {
				return errors.New("Claude inspection failed (check claude auth status and model)")
			}
			s.result.Summary = e.Result
			done = true
		}
	}
}
