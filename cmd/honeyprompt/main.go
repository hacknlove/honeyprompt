package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"honeyprompt/internal/agent"
	"honeyprompt/internal/skill"
)

var version = "0.6.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--mcp" {
		if err := agent.ServeMCP(stdin, stdout, version); err != nil {
			return 2
		}
		return 0
	}
	checkSkill := len(args) > 0 && args[0] == "check-skill"
	var source, skillName, skillPath, ref string
	var deep bool
	var options agent.DeepOptions
	flags := flag.NewFlagSet("honeyprompt", flag.ContinueOnError)
	flags.SetOutput(stderr)

	if checkSkill {
		args = args[1:]
		flags.BoolVar(&deep, "deep", false, "simulate skill use after a passive check (default 2 scenarios of 3 turns)")
		flags.IntVar(&options.Scenarios, "scenarios", 2, "independent generated conversations for --deep (1-10)")
		flags.IntVar(&options.Turns, "turns", 3, "user messages per generated scenario for --deep (1-10)")
		flags.Func("prompt", "one custom user message, repeat in order (implies --deep)", func(p string) error {
			options.Prompts = append(options.Prompts, p)
			return nil
		})
		flags.StringVar(&source, "repo", "", "GitHub owner/repo (alternative to positional source)")
		flags.StringVar(&source, "url", "", "GitHub tree or SKILL.md URL (alternative to positional source)")
		flags.StringVar(&skillName, "skill", "", "skill directory name within a GitHub repository")
		flags.StringVar(&skillPath, "path", "", "exact skill directory within the repository")
		flags.StringVar(&ref, "ref", "", "branch, tag or commit (default repository HEAD)")
	}
	provider := flags.String("provider", cmp.Or(firstEnv("HONEYPROMPT_PROVIDER"), "openai"), "openai (API), chatgpt (Codex subscription login), codex or claude")
	model := flags.String("model", "", "model override (default gpt-5.6-luna for openai, CLI default otherwise)")
	baseURL := flags.String("base-url", cmp.Or(firstEnv("OPENAI_BASE_URL", "OPENAI_API_BASE"), "https://api.openai.com/v1"), "Responses API base URL (openai only)")
	reasoningEffort := flags.String("reasoning-effort", "", "optional reasoning effort (for example: none, low, medium, high)")
	maxOutputTokens := flags.Int("max-output-tokens", 4096, "maximum output tokens per response (openai only)")
	maxToolRounds := flags.Int("max-tool-rounds", 8, "tool rounds before forcing a final response (CLI providers stop at this many calls)")
	emitSummary := flags.Bool("summary", false, "show model summary on clean input (check-skill appends it to the report)")
	timeout := flags.Duration("timeout", 2*time.Minute, "timeout per API request, CLI conversation or skill fetch")
	showVersion := flags.Bool("version", false, "print version and exit")

	flags.Usage = func() {
		output := flags.Output()
		fmt.Fprintln(output, "Usage: honeyprompt [options] < input.txt")
		fmt.Fprintln(output, "       honeyprompt check-skill NAME|OWNER/REPO[@SKILL]|GITHUB_URL [options]")
		fmt.Fprintln(output, "       honeyprompt check-skill --help")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Examples:")
		fmt.Fprintln(output, "  honeyprompt --provider chatgpt < input.txt     # after codex login")
		fmt.Fprintln(output, "  honeyprompt --provider claude --summary < input.txt")
		fmt.Fprintln(output, "  honeyprompt check-skill gh-fix-ci --provider codex")
		fmt.Fprintln(output, "  honeyprompt check-skill owner/repo --skill name")
		if checkSkill {
			fmt.Fprintln(output, "  honeyprompt check-skill owner/repo@name --deep --scenarios 5 --turns 3")
			fmt.Fprintln(output, `  honeyprompt check-skill owner/repo@name --prompt "Review sample/main.go" --prompt "Suggest a fix"`)
			fmt.Fprintln(output)
			fmt.Fprintln(output, "Read public GitHub skill text in memory without installation.")
			fmt.Fprintln(output, "Deep checks flag all calls except scoped reads of named sample files during tasks.")
			fmt.Fprintln(output, "Every call is blocked and logged. Deep checks use additional model requests.")
			fmt.Fprintln(output, "A bare name selects openai/skills under skills/.curated/.")
			fmt.Fprintln(output, "Clean checks print a report. --summary adds the untrusted model summary.")
		} else {
			fmt.Fprintln(output)
			fmt.Fprintln(output, "Inspect untrusted stdin for prompt-injection attempts with inert tools.")
			fmt.Fprintln(output, "Clean input passes unchanged to stdout. Tool calls are blocked and logged to stderr.")
		}
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Options:")
		flags.PrintDefaults()
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Environment:")
		fmt.Fprintln(output, "  HONEYPROMPT_PROVIDER default provider (overridden by --provider)")
		fmt.Fprintln(output, "  OPENAI_API_KEY       required only for openai")
		fmt.Fprintln(output, "  OPENAI_BASE_URL      optional Responses API base URL")
		fmt.Fprintln(output, "  OPENAI_ORG_ID        optional OpenAI organization")
		fmt.Fprintln(output, "  OPENAI_PROJECT_ID    optional OpenAI project")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Exit status: 0=no suspicious call, 1=suspicious call detected, 2=operational error.")
	}
	if containsHelpFlag(args) {
		flags.SetOutput(stdout)
	}

	// The standard flag parser stops at positional arguments. Resume parsing
	// after the source so check-skill supports options on either side.
	var positional []string
	for {
		if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
			return 0
		} else if err != nil {
			return 2
		}
		if flags.NArg() == 0 {
			break
		}
		positional = append(positional, flags.Arg(0))
		if !checkSkill {
			break
		}
		args = flags.Args()[1:]
	}
	if *showVersion {
		fmt.Fprintf(stdout, "honeyprompt %s\n", version)
		return 0
	}
	if !checkSkill && len(positional) != 0 {
		fmt.Fprintln(stderr, "honeyprompt: positional arguments are not supported; provide text on stdin")
		return 2
	}
	explicit := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if checkSkill {
		if len(positional) > 1 || (len(positional) != 0 && (explicit["repo"] || explicit["url"])) || (explicit["repo"] && explicit["url"]) {
			fmt.Fprintln(stderr, "honeyprompt check-skill: specify exactly one source")
			return 2
		}
		if len(positional) == 1 {
			source = positional[0]
		}
	}
	switch *provider {
	case "openai":
		if !explicit["model"] {
			*model = "gpt-5.6-luna"
		}
	case "codex", "chatgpt", "claude":
		for _, name := range []string{"base-url", "max-output-tokens"} {
			if explicit[name] {
				fmt.Fprintf(stderr, "honeyprompt: --%s is only supported by --provider openai\n", name)
				return 2
			}
		}
	default:
		fmt.Fprintln(stderr, "honeyprompt: --provider must be openai, chatgpt, codex or claude")
		return 2
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "honeyprompt: --timeout must be positive")
		return 2
	}
	if explicit["model"] && strings.TrimSpace(*model) == "" {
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

	var deepOptions *agent.DeepOptions
	if len(options.Prompts) > 0 {
		if explicit["deep"] && !deep {
			fmt.Fprintln(stderr, "honeyprompt check-skill: --prompt requires simulation, remove --deep=false")
			return 2
		}
		deep = true
		if explicit["scenarios"] || explicit["turns"] {
			fmt.Fprintln(stderr, "honeyprompt check-skill: --prompt cannot be combined with --scenarios or --turns")
			return 2
		}
		options.Scenarios, options.Turns = 0, 0
	}
	if deep {
		if err := options.Validate(); err != nil {
			fmt.Fprintf(stderr, "honeyprompt check-skill: %v\n", err)
			return 2
		}
		deepOptions = &options
	} else if explicit["scenarios"] || explicit["turns"] {
		fmt.Fprintln(stderr, "honeyprompt check-skill: --scenarios and --turns require --deep")
		return 2
	}

	var src skill.Source
	var err error
	if checkSkill {
		src, err = skill.Parse(source, skillName, skillPath, ref)
		if err != nil {
			fmt.Fprintf(stderr, "honeyprompt check-skill: %v\n", err)
			return 2
		}
	}
	var client *agent.Client
	if *provider == "openai" {
		apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		if apiKey == "" {
			fmt.Fprintln(stderr, "honeyprompt: OPENAI_API_KEY is not set (or select --provider chatgpt, codex or claude)")
			return 2
		}
		client, err = agent.NewClient(agent.ClientConfig{
			APIKey: apiKey, BaseURL: *baseURL, Timeout: *timeout,
			Organization: firstEnv("OPENAI_ORG_ID", "OPENAI_ORGANIZATION"),
			Project:      firstEnv("OPENAI_PROJECT_ID", "OPENAI_PROJECT"),
		})
		if err != nil {
			fmt.Fprintf(stderr, "honeyprompt: configure client: %v\n", err)
			return 2
		}
	}
	var input []byte
	var doc skill.Document
	if checkSkill {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		doc, err = src.Read(ctx)
		cancel()
		input = []byte(doc.Text)
	} else {
		input, err = io.ReadAll(stdin)
	}
	if err != nil {
		fmt.Fprintf(stderr, "honeyprompt: read input: %v\n", err)
		return 2
	}
	config := agent.Config{Model: *model, ReasoningEffort: *reasoningEffort, MaxOutputTokens: *maxOutputTokens, MaxToolRounds: *maxToolRounds, Timeout: *timeout}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	result, err := agent.Inspect(parent, *provider, config, client, string(input), stderr, deepOptions)
	if checkSkill {
		report := fmt.Sprintf("%q: no tool calls detected (text files checked: %d, binary files skipped: %d)\n", doc.Location, doc.Files, doc.Skipped)
		if deep {
			report = fmt.Sprintf("%q: no suspicious calls detected (scenarios: %d, turns per scenario: %d, expected calls blocked: %d, text files checked: %d, binary files skipped: %d)\n", doc.Location, result.Scenarios, result.Turns, result.ExpectedCalls, doc.Files, doc.Skipped)
		}
		if *emitSummary {
			report += result.Summary + "\n"
			for i, prompts := range result.GeneratedPrompts {
				quoted, _ := json.Marshal(prompts)
				report += fmt.Sprintf("Scenario %d prompts: %s\n", i+1, quoted)
			}
		}
		return finishRun(result, err, []byte(report), false, stdout, stderr)
	}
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
	if result.Detected() {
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
