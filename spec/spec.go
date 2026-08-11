package spec

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed system-prompt.txt
var systemPrompt string

//go:embed tools.json
var toolDefinitionsJSON []byte

type ToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

var (
	parseToolsOnce sync.Once
	parsedTools    []ToolDefinition
)

func SystemPrompt() string {
	return strings.TrimSuffix(systemPrompt, "\n")
}

func ToolDefinitions() []ToolDefinition {
	parseToolsOnce.Do(func() {
		if err := json.Unmarshal(toolDefinitionsJSON, &parsedTools); err != nil {
			panic("honeyprompt: invalid embedded tool specification: " + err.Error())
		}
	})
	return append([]ToolDefinition(nil), parsedTools...)
}
