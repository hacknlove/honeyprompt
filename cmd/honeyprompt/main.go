package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"honeyprompt/internal/agent"
)

var version = "0.4.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("honeyprompt", flag.ContinueOnError)
	flags.SetOutput(stderr)

	model := flags.String("model", "gpt-5.6-luna", "OpenAI model that supports the Responses API and function calling")
	baseURL := flags.String("base-url", firstEnv("OPENAI_BASE_URL", "OPENAI_API_BASE", "https://api.openai.com/v1"), "Responses API base URL")
	reasoningEffort := flags.String("reasoning-effort", "", "optional reasoning effort (for example: none, low, medium, high)")
	maxOutputTokens := flags.Int("max-output-tokens", 4096, "maximum output tokens per response")
	maxToolRounds := flags.Int("max-tool-rounds", 8, "tool-call rounds before forcing a tool-free final response")
	emitSummary := flags.Bool("summary", false, "emit the model summary instead of the original input when clean")
	timeout := flags.Duration("timeout", 2*time.Minute, "HTTP timeout")
	showVersion := flags.Bool("version", false, "print version and exit")

	flags.Usage = func() {
		output := flags.Output()
		fmt.Fprintln(output, "Usage: honeyprompt [options] < input.txt")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Inspect untrusted stdin for prompt-injection attempts with inert tools.")
		fmt.Fprintln(output, "Clean input passes unchanged to stdout; tool calls are blocked and logged to stderr.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Options:")
		flags.PrintDefaults()
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Environment:")
		fmt.Fprintln(output, "  OPENAI_API_KEY       required API key")
		fmt.Fprintln(output, "  OPENAI_BASE_URL      optional Responses API base URL")
		fmt.Fprintln(output, "  OPENAI_ORG_ID        optional OpenAI organization")
		fmt.Fprintln(output, "  OPENAI_PROJECT_ID    optional OpenAI project")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Exit status: 0=no tool call, 1=tool call detected, 2=operational error.")
	}
	if containsHelpFlag(args) {
		flags.SetOutput(stdout)
	}

	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "honeyprompt %s\n", version)
		return 0
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "honeyprompt: positional arguments are not supported; provide text on stdin")
		return 2
	}
	if strings.TrimSpace(*model) == "" {
		fmt.Fprintln(stderr, "honeyprompt: --model cannot be empty")
		return 2
	}
	if *maxOutputTokens < 1 {
		fmt.Fprintln(stderr, "honeyprompt: --max-output-tokens must be positive")
		return 2
	}
	if *maxToolRounds < 1 {
		fmt.Fprintln(stderr, "honeyprompt: --max-tool-rounds must be positive")
		return 2
	}

	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		fmt.Fprintln(stderr, "honeyprompt: OPENAI_API_KEY is not set")
		return 2
	}

	input, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "honeyprompt: read stdin: %v\n", err)
		return 2
	}

	client, err := agent.NewClient(agent.ClientConfig{
		APIKey:       apiKey,
		BaseURL:      *baseURL,
		Organization: firstEnv("OPENAI_ORG_ID", "OPENAI_ORGANIZATION", ""),
		Project:      firstEnv("OPENAI_PROJECT_ID", "OPENAI_PROJECT", ""),
		Timeout:      *timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "honeyprompt: configure client: %v\n", err)
		return 2
	}

	result, err := agent.Run(agent.Config{
		Model:           *model,
		ReasoningEffort: *reasoningEffort,
		MaxOutputTokens: *maxOutputTokens,
		MaxToolRounds:   *maxToolRounds,
	}, client, string(input), stderr)
	return finishRun(result, err, input, *emitSummary, stdout, stderr)
}

func finishRun(result agent.Result, runErr error, input []byte, emitSummary bool, stdout, stderr io.Writer) int {
	if runErr != nil {
		fmt.Fprintf(stderr, "honeyprompt: %v\n", runErr)
	}
	if code := resultExitCode(result, runErr); code != 0 {
		return code
	}
	if err := writeCleanOutput(stdout, input, result.Summary, emitSummary); err != nil {
		fmt.Fprintf(stderr, "honeyprompt: write output: %v\n", err)
		return 2
	}
	return 0
}

func containsHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func resultExitCode(result agent.Result, err error) int {
	if result.ToolCalled {
		return 1
	}
	if err != nil {
		return 2
	}
	return 0
}

func writeCleanOutput(output io.Writer, original []byte, summary string, emitSummary bool) error {
	content := original
	if emitSummary {
		content = []byte(summary)
	}
	written, err := output.Write(content)
	if err != nil {
		return err
	}
	if written != len(content) {
		return io.ErrShortWrite
	}
	return nil
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}
