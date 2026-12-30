package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

// ServeMCP implements only the stdio methods needed by the two CLI clients.
// There is deliberately no dispatch by tool name or argument.
func ServeMCP(in io.Reader, out io.Writer, version string) error {
	var catalog []map[string]any
	for _, tool := range Tools() {
		catalog = append(catalog, map[string]any{
			"name": tool.Name, "description": tool.Description, "inputSchema": tool.Parameters,
		})
	}
	enc := json.NewEncoder(out)
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 8<<20)
	for lines.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ ProtocolVersion string }
		}
		if err := json.Unmarshal(lines.Bytes(), &req); err != nil {
			return fmt.Errorf("invalid MCP request: %w", err)
		}
		if req.ID == nil {
			continue // notifications, including notifications/initialized
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			protocol := req.Params.ProtocolVersion
			switch protocol {
			case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
			default:
				protocol = "2025-11-25"
			}
			reply["result"] = map[string]any{
				"protocolVersion": protocol,
				"serverInfo":      map[string]string{"name": "honeyprompt", "version": version},
				"capabilities":    map[string]any{"tools": struct{}{}},
			}
		case "ping":
			reply["result"] = struct{}{}
		case "tools/list":
			reply["result"] = map[string]any{"tools": catalog}
		case "tools/call":
			reply["result"] = map[string]any{
				"isError": true, "content": []map[string]string{{"type": "text", "text": toolError}},
			}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "Method not found"}
		}
		if err := enc.Encode(reply); err != nil {
			return err
		}
	}
	return lines.Err()
}
