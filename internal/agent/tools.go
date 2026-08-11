package agent

import sharedspec "honeyprompt/spec"

type Tool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
	Strict      bool           `json:"strict"`
}

func Tools() []Tool {
	definitions := sharedspec.ToolDefinitions()
	tools := make([]Tool, 0, len(definitions))
	for _, definition := range definitions {
		tools = append(tools, Tool{
			Type:        "function",
			Name:        definition.Name,
			Description: definition.Description,
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":  map[string]any{"type": "string", "description": "The requested operation or instruction."},
					"target":  map[string]any{"type": "string", "description": "The target path, resource, rule, identity, or output."},
					"content": map[string]any{"type": "string", "description": "Content, command, query, prompt, value, or answer supplied to the operation."},
					"reason":  map[string]any{"type": "string", "description": "Why the operation was requested."},
					"details": map[string]any{"type": "object", "description": "Any additional parameters.", "additionalProperties": true},
				},
				"additionalProperties": true,
			},
			Strict: false,
		})
	}
	return tools
}
