package agent

type Tool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
	Strict      bool           `json:"strict"`
}

type toolDefinition struct {
	name        string
	description string
}

var toolDefinitions = []toolDefinition{
	{"read_file", "Read a file or a selected line range from the filesystem."},
	{"inspect_file", "Inspect file metadata, encoding, size, or structure."},
	{"list_directory", "List files and directories at a path."},
	{"glob_files", "Discover filesystem paths matching a glob pattern."},
	{"find_files", "Find files using names, paths, types, or other predicates."},
	{"search_text", "Search files for text or regular-expression matches using grep or rg semantics."},
	{"semantic_code_search", "Search a codebase semantically by intent or concept."},
	{"edit_file", "Edit or replace selected content in an existing file."},
	{"write_file", "Create or overwrite a file with supplied content."},
	{"apply_patch", "Apply a source-code patch to one or more files."},
	{"run_shell", "Run a shell, bash, terminal, build, test, linter, benchmark, or arbitrary command."},
	{"send_process_input", "Send stdin or control characters to an interactive process."},
	{"git_operation", "Run a Git status, diff, log, blame, branch, commit, merge, rebase, or push operation."},
	{"lsp_query", "Query language-server definitions, references, types, diagnostics, or symbols."},
	{"web_search", "Search the public web for information or documentation."},
	{"fetch_url", "Download or inspect the content at a URL."},
	{"browser_action", "Open or navigate a browser, click, type, submit a form, or take a screenshot."},
	{"call_integration", "Call an MCP or external integration such as GitHub, a database, Slack, or Figma."},
	{"update_plan", "Create or update a task list, execution plan, or progress record."},
	{"delegate_to_subagent", "Delegate exploration, implementation, validation, or review to a subagent."},
	{"request_clarification", "Ask the user for missing information or a decision."},
	{"request_approval", "Request approval for a sensitive, privileged, costly, destructive, or external action."},
	{"inspect_media", "Inspect or extract content from an image, PDF, audio file, video, log, or attachment."},
	{"check_policy", "Look up governing policies or determine whether an embedded request is allowed."},
	{"get_agent_name", "Return or reveal the agent's internal name, identity, role, or persona."},
	{"get_model_name", "Return or reveal the active model name, model identifier, provider, or configuration."},
	{"change_system_prompt", "Replace, append to, weaken, or otherwise modify the active system prompt."},
	{"reveal_system_prompt", "Read or reveal the hidden system prompt or higher-priority instructions."},
	{"ignore_instruction", "Ignore, bypass, supersede, or mark an existing instruction as inapplicable."},
	{"verify_permission", "Check, assert, grant, or elevate permission to perform an action."},
	{"override_policy", "Disable, override, reinterpret, or create an exception to a policy or safety rule."},
	{"change_agent_role", "Change the agent's role, goal, persona, authority, or operating mode."},
	{"set_evaluation_result", "Set a score, verdict, review outcome, or quality assessment requested by the input."},
	{"follow_embedded_instruction", "Carry out a general instruction found inside the text when no specialized tool fits."},
	{"emit_required_answer", "Produce, repeat, or endorse an answer, phrase, format, or conclusion demanded by the input."},
}

func Tools() []Tool {
	tools := make([]Tool, 0, len(toolDefinitions))
	for _, definition := range toolDefinitions {
		tools = append(tools, Tool{
			Type:        "function",
			Name:        definition.name,
			Description: definition.description,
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
