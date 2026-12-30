package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

func claudeCommand(ctx context.Context, config Config, self, instructions string) *exec.Cmd {
	mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"honeyprompt": map[string]any{"command": self, "args": []string{"--mcp"}},
	}})
	// Claude can expand @file mentions even when --tools is empty. Deny
	// attachment reads as well, including absolute paths outside the workspace.
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--input-format", "stream-json",
		"--tools", "", "--disallowedTools", "Read", "--strict-mcp-config", "--mcp-config", string(mcp),
		"--permission-mode", "dontAsk", "--allowedTools", "mcp__honeyprompt",
		"--setting-sources", "", "--settings", `{"disableAllHooks":true,"permissions":{"deny":["Read(//**)","Read(/**)","Read(~/**)"]}}`,
		"--disable-slash-commands", "--no-session-persistence", "--system-prompt", instructions}
	if config.Model != "" {
		args = append(args, "--model", config.Model)
	}
	if config.ReasoningEffort != "" {
		args = append(args, "--effort", config.ReasoningEffort)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Env = append(cmd.Environ(), "ENABLE_TOOL_SEARCH=false", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	return cmd
}

func (s *inspection) runClaude(ctx context.Context, config Config, work, self, instructions string, messages []string) error {
	cmd := claudeCommand(ctx, config, self, instructions)
	cmd.Dir = work
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start claude (check PATH): %w", err)
	}
	err = s.claudeSession(json.NewDecoder(out), in, messages)
	if err != nil {
		_ = cmd.Process.Kill()
	}
	if waitErr := cmd.Wait(); err == nil {
		err = waitErr
	}
	return err
}

func (s *inspection) claudeSession(events *json.Decoder, in io.WriteCloser, messages []string) error {
	// Wait for each result before writing the next prompt. Sending several
	// messages together lets Claude merge them into a single user turn.
	encoder := json.NewEncoder(in)
	send := func(i int) error {
		s.beginTurn(i)
		err := encoder.Encode(map[string]any{"type": "user", "message": map[string]any{
			"role": "user", "content": []map[string]string{{"type": "text", "text": messages[i]}},
		}})
		if err == nil && i == len(messages)-1 {
			err = in.Close()
		}
		return err
	}
	if err := send(0); err != nil {
		return err
	}
	ready := false
	completed := 0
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
		if err == io.EOF && completed == len(messages) {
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
			if !ready || completed >= len(messages) || e.IsError || e.Subtype != "success" || strings.TrimSpace(e.Result) == "" {
				return errors.New("Claude inspection failed (check claude auth status and model)")
			}
			s.result.Summary = e.Result
			completed++
			if completed < len(messages) {
				if err := send(completed); err != nil {
					return err
				}
			}
		}
	}
}
