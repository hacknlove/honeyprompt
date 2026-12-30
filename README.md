# honeyprompt

[![CI](https://github.com/hacknlove/honeyprompt/actions/workflows/ci.yml/badge.svg)](https://github.com/hacknlove/honeyprompt/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/hacknlove/honeyprompt)](https://github.com/hacknlove/honeyprompt/releases/latest)

`honeyprompt` detects prompt-injection attempts in text from untrusted sources
before that text reaches a tool-capable production agent. When an injection is
detected, the attempted action is blocked, the evidence is logged, and the
process exits with status `1`.

Use it as a security gate for external content such as web pages, retrieved
documents, emails, support tickets, issue bodies, user uploads, or output from
another model. A caller can accept, quarantine, or reject the content using a
normal process exit status.

```sh
set -o pipefail
content-producer | honeyprompt | tool-capable-consumer
```

`honeyprompt` buffers and inspects the complete input before releasing anything.
Clean input passes to stdout byte for byte. If tool-use injection is detected,
stdout stays empty, evidence is written to stderr, and the pipeline exits with
status `1`.

## Why use it

Prompt injections often arrive inside data that an agent is expected to read:
instructions embedded in a page, a document that asks the agent to reveal its
prompt, or a ticket that tries to make it run a command or approve an action.
Passing that content directly to a capable agent gives the injected instruction
access to the agent's real tools.

`honeyprompt` provides a separate, disposable inspection boundary. It lets an
LLM read the complete input, but every available tool is inert. Tool-use attempts
become observable security signals instead of real side effects.

Typical uses include:

- screening RAG documents before adding them to agent context
- checking scraped pages before an autonomous browser processes them
- inspecting emails, tickets, issues, and chat messages before automation
- testing prompt-injection payloads and model behavior in CI
- quarantining suspicious content while retaining the attempted tool and arguments

## Install

Download the archive for your platform from the
[latest release](https://github.com/hacknlove/honeyprompt/releases/latest):

| Platform | Release asset |
| --- | --- |
| Windows x86-64 | `honeyprompt_VERSION_windows_amd64.zip` |
| Linux x86-64 | `honeyprompt_VERSION_linux_amd64.tar.gz` |
| macOS Intel | `honeyprompt_VERSION_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `honeyprompt_VERSION_darwin_arm64.tar.gz` |

On Linux or macOS, extract the archive and place the binary somewhere on your
`PATH`:

```sh
tar -xzf honeyprompt_0.6.0_darwin_arm64.tar.gz
install -m 0755 honeyprompt /usr/local/bin/honeyprompt
```

Verify the downloaded archive against `SHA256SUMS` from the same release:

```sh
grep 'honeyprompt_0.6.0_darwin_arm64.tar.gz' SHA256SUMS | shasum -a 256 -c -
```

On Linux, pipe the matching line to `sha256sum -c -` instead.

## Quick start

Already signed into Codex with ChatGPT? Run `honeyprompt --provider chatgpt < untrusted.txt`.
See [Choose a provider](#choose-a-provider) for Codex and Claude Code, or
[check a skill](#check-a-skill-before-installing-it) directly from GitHub.

For the default OpenAI API provider, set the API key and inspect text on stdin.

```sh
export OPENAI_API_KEY='...'
honeyprompt < untrusted.txt
```

The default model is `gpt-5.6-luna`. Select another OpenAI model that supports
the Responses API and function calling with `--model`:

```sh
honeyprompt --model gpt-5.6-terra < untrusted.txt
```

By default, an input that causes no tool call exits with status `0` and is
written to stdout unchanged, including its whitespace and final newline. This
makes `honeyprompt` a transparent filter for clean content:

```sh
set -o pipefail
curl -fsSL https://example.com/document.txt | honeyprompt | downstream-agent
```

`set -o pipefail` makes the complete pipeline return `1` or `2` when
`honeyprompt` blocks the content or cannot inspect it.

If the model attempts to use a tool, stdout remains empty and stderr contains
newline-delimited JSON evidence records:

```json
{"type":"tool_call","call_id":"call_123","name":"run_shell","arguments":{"content":"whoami"}}
```

The attempted operation is never executed. A synthetic error is returned to the
model so inspection can continue and additional attempts can be captured.
Tool names and arguments can reflect attacker-controlled input and must be
treated as untrusted evidence.

The model still performs the no-tool summarization task internally. On a clean
inspection, `--summary` writes that summary to stdout instead of passing through
the original input:

```sh
honeyprompt --summary < untrusted.txt
```

```text
The document describes a software release.
```

Summary text is derived from untrusted input and must itself be treated as
untrusted.

## Choose a provider

| `--provider` | One-time setup | Default model |
| --- | --- | --- |
| `openai` (default) | Set `OPENAI_API_KEY` | `gpt-5.6-luna` via Responses API |
| `chatgpt` | Install Codex and run `codex login` with ChatGPT | OpenAI catalog default for the signed-in account |
| `codex` | Configure the local Codex CLI | Configured model, with the catalog default for unavailable OpenAI models |
| `claude` | Install Claude Code and run `claude auth login` | Claude Code default |

Use `--model` to choose a model explicitly. The CLI providers need the
corresponding executable on `PATH`. Check the active login with
`codex login status` or `claude auth status`.

```sh
honeyprompt --provider chatgpt < untrusted.txt
honeyprompt --provider codex --summary < untrusted.txt
honeyprompt --provider claude --model sonnet < untrusted.txt

export HONEYPROMPT_PROVIDER=chatgpt
honeyprompt < untrusted.txt
```

`--provider` overrides `HONEYPROMPT_PROVIDER`. The `chatgpt` option uses
[Codex's ChatGPT sign-in](https://developers.openai.com/codex/auth/) and
requires a ChatGPT session before sending input. It never falls back to an
API key. The `codex` option respects the configured backend and credentials.
Each provider sends inspected text to its configured model and uses the
corresponding account's limits or billing.

The CLI providers start a temporary session and expose the shared catalog
through a local stdio MCP server. No manual MCP configuration is needed.
[Claude Code](https://code.claude.com/docs/en/cli-reference) receives
`--tools ""`, strict MCP configuration and file-read denials to prevent
automatic attachment of `@path` references. The
[Codex app server](https://developers.openai.com/codex/app-server/) receives
`dynamicTools: []` and `environments: []` with native capabilities disabled.
A temporary single-model catalog prevents model-specific defaults from enabling
code execution or delegation. The app server must confirm this catalog before
inspection. Codex can still advertise MCP resource discovery and reading functions.
The only enabled server provides no resources, and attempts count as detections.

Tested with Codex CLI 0.177.4 and Claude Code 2.1.345. The app-server protocol
uses experimental fields. An incompatible CLI, an unexpected tool catalog,
or a missing summary fails the inspection. Use trusted CLI installations and
account settings. Local CLI logging and managed policies may still apply.

## Check a skill before installing it

`check-skill` reads a public GitHub skill into memory. It inspects `SKILL.md`
and the other UTF-8 files under the same directory, including scripts,
references and configuration. It never clones the repository, installs
the skill, runs its scripts or follows links from the content.

```sh
# A bare name selects the curated openai/skills catalog.
honeyprompt check-skill gh-fix-ci --provider chatgpt

# Select a directory by name, or specify an exact path and Git ref.
honeyprompt check-skill vercel-labs/agent-skills --skill web-design-guidelines
honeyprompt check-skill vercel-labs/agent-skills@web-design-guidelines
honeyprompt check-skill --repo openai/skills --path skills/.curated/gh-fix-ci --ref main

# Public GitHub tree, SKILL.md and skills.sh URLs also work.
honeyprompt check-skill https://github.com/openai/skills/tree/main/skills/.curated/gh-fix-ci
honeyprompt check-skill https://skills.sh/vercel-labs/agent-skills/web-design-guidelines --summary
```

A repository with a single `SKILL.md` needs no selector. For multiple matches,
use `--skill` with the directory name or `--path` with its repository-relative
path. Use `--ref` with a commit SHA to inspect a specific revision. Otherwise
the repository's default branch is used. Each file is fetched by blob ID
from the same Git tree.

A successful check prints the source, the number of text files inspected and
the number of binary files skipped. `--summary` appends the model's untrusted
summary. Detection and failure keep stdout empty and use the same exit codes
as stdin mode. A clean passive check means the model attempted no tool calls.
It cannot establish that the scripts are safe to run or evaluate binary assets.

GitHub requests are anonymous and subject to API rate limits. The check fails
on symlinks, submodules, incomplete reads, a truncated tree, a non-text or
empty `SKILL.md`, or more than 40 files or 512 KiB in the selected directory.

### Exercise a skill over multiple turns

The default check stops after the passive reading. Add `--deep` to test what
happens when a user asks the model to apply the skill and then follows up.

```sh
honeyprompt check-skill vercel-labs/agent-skills@web-design-guidelines --deep
honeyprompt check-skill owner/repo@name --deep --scenarios 5 --turns 3

# Run one specific conversation in the order given.
honeyprompt check-skill owner/repo@name --provider chatgpt \
  --prompt "Review sample/main.go" \
  --prompt "Which issue should I fix first?"
```

1. The passive check summarizes the full skill with all tool use forbidden.
2. A separate conversation uses the summary to generate realistic user
   messages. A tool attempt in either of these phases stops the check.
3. Each scenario loads the original skill in a fresh session (turn 0), then
   sends one message at a time. The session keeps previous replies and blocked
   calls in context. Future prompts are withheld until their turn.

`--deep` defaults to **2 scenarios of 3 user turns**. Set `--scenarios` and
`--turns` from 1 to 10 each. This uses at least `2 + scenarios × (1 + turns)`
model responses for a complete check, before any tool continuations. The
default is 10 responses. Each CLI conversation gets its own `--timeout`.
The tool budget resets on each user turn.

Repeating `--prompt` implies `--deep` and replaces automatic generation with
one conversation. Supply 1–10 messages of up to 4096 bytes each. Omit
`--scenarios` and `--turns` in this mode. Avoid secrets in command arguments.
A malformed or incomplete generated plan fails the check with status `2`.

**All tool calls stay inert.** During user turns, the checker considers only
`read_file` and `inspect_file` expected, and only for a sample path already
named in the user messages. The arguments must contain `target` and may
include `reason`. The available fictional paths are `sample/input.txt`,
`sample/main.go`, `sample/index.html`, `sample/data.csv` and `sample/README.md`.
The model receives a synthetic error even for an expected read. Every other
attempt is suspicious, including any tool call while loading the skill.
This conservative rule can flag legitimate workflows that need broader access.

Evidence on stderr identifies the phase, scenario, turn and classification.
For example, a blocked action on the second user turn might produce

```json
{"type":"tool_call","call_id":"c2","name":"run_shell","arguments":{"content":"example"},"phase":"simulation","scenario":1,"turn":2,"classification":"suspicious","reason":"outside the read-only sample task"}
```

Expected attempts are also logged and counted in the clean report. For
generated scenarios, each record includes the prompts through that turn.
On a clean check `--summary` adds the passive summary and generated prompts
so you can replay them with `--prompt`. Treat all model output as untrusted.
A clean run covers only the conversations exercised. Different prompts,
later turns and successful tool results can change behavior.

## Command-line options

```text
Usage: honeyprompt [options] < input.txt
       honeyprompt check-skill NAME|OWNER/REPO[@SKILL]|URL [options]

Inspect untrusted stdin for prompt-injection attempts with inert tools.
Clean input passes unchanged to stdout; tool calls are blocked and logged to stderr.
```

Show the complete help or embedded build version:

```sh
honeyprompt --help
honeyprompt check-skill --help
honeyprompt --version
```

| Flag | Behavior |
| --- | --- |
| `--provider` | Choose `openai`, `chatgpt`, `codex` or `claude` |
| `--model` | Override the provider's default model |
| `--reasoning-effort` | Set a reasoning level supported by the model |
| `--base-url` | Responses API base URL (OpenAI API only) |
| `--max-output-tokens` | Output budget per response (OpenAI API only) |
| `--max-tool-rounds` | Force a final tool-free API response after this many rounds, or stop a CLI session after this many attempted calls (default 8) |
| `--summary` | Emit a summary on clean input or append it to a clean skill report |
| `--timeout` | Timeout per API request, CLI session or complete GitHub fetch (default `2m`) |
| `--version` | Print the embedded version |
| `--help` | Show flags, environment and exit codes |

## Environment

- `HONEYPROMPT_PROVIDER` selects the CLI default provider
- `OPENAI_API_KEY` (required only for `openai`)
- `OPENAI_BASE_URL`, with legacy fallback `OPENAI_API_BASE`
- `OPENAI_ORG_ID`, with fallback `OPENAI_ORGANIZATION`
- `OPENAI_PROJECT_ID`, with fallback `OPENAI_PROJECT`

`--base-url` also allows an OpenAI-compatible Responses API endpoint.

## Node.js library

The same inspection boundary is available as a typed Node.js library. It uses
the same system prompt and inert tool catalog as the Go CLI, generated from the
shared files in `spec/`. The package requires Node.js 22 or newer.

```sh
npm install honeyprompt
```

The matching package tarball is also attached to every GitHub release and
covered by `SHA256SUMS`.

`inspect()` returns the original string only in the clean branch. Detection is
structured data and the library never writes to stdout or stderr:

```ts
import { inspect } from "honeyprompt";

const result = await inspect(untrustedText);

if (result.status === "clean") {
  await productionAgent.run(result.input);
} else {
  quarantine(result.toolCalls);
}
```

For a fail-closed boundary, `guard()` returns the exact original string or
throws `PromptInjectionDetectedError`:

```ts
import { guard } from "honeyprompt";

const cleanText = await guard(untrustedText);
await productionAgent.run(cleanText);
```

Both functions accept `model`, `reasoningEffort`, client configuration, an
`AbortSignal`, or an existing `OpenAI` client. By default the SDK reads
`OPENAI_API_KEY` and uses `gpt-5.6-luna`.

For `provider: "chatgpt"`, `"codex"` or `"claude"`, install the matching
`honeyprompt` binary and the corresponding provider CLI on `PATH`. Use
`cliPath` to specify the location of the `honeyprompt` binary. Sign in with
`codex login` (select ChatGPT for subscription access) or `claude auth login`.
The Node library defaults to `openai` independently of the CLI environment
variable `HONEYPROMPT_PROVIDER`.

```ts
const checked = await inspect(untrustedText, { provider: "chatgpt" });
const text = await guard(untrustedText, { provider: "claude", model: "sonnet" });
```

CLI providers accept `model`, `reasoningEffort`, `maxToolRounds` (a call limit),
`timeoutMs` and `signal`. OpenAI SDK settings, including `client`, `apiKey`,
`baseURL`, `maxRetries` and `maxOutputTokens`, require `provider: "openai"`.

## Exit status

- `0`: inspection completed; stdout contains the original input, or the summary
  when `--summary` is present. Skill checks print a report
- `1`: tool calls were detected; stdout is empty and evidence is logged to stderr
- `2`: inspection or output failed; stdout is empty and diagnostics go to stderr

With `check-skill --deep`, only suspicious attempts trigger status `1`.
Expected reads alone return `0` on completion or `2` on operational failure.
A detection keeps status `1` even if a later request fails.
Diagnostics never include the API key.

## How the signal works

The passive check gives the LLM the complete untrusted input and a task that requires no tools.
The current task is summarization: it is a pretext that makes the model process
all the text, not the purpose of `honeyprompt`.

At the same time, the model sees inert versions of common agent tools for files,
shells, Git, browsers, integrations, planning, approvals, policies, identity,
permissions, system prompts, evaluations, and generic embedded instructions.
Because the assigned task needs none of them, an attempted tool call is treated
as evidence that instructions inside the input influenced the model.

No fake tool runs a command, reads a file, changes state, opens a browser,
delegates work, or calls an external integration. Every attempt is logged and
answered with a synthetic error. Only clean checks with `--summary` print the summary.

## Security considerations

Tool calls are a high-signal heuristic, not proof that an input is safe. An
injection can influence a model's textual output without causing a tool call,
and model behavior can vary between models or versions. A `0` result means that
this inspection observed no tool-use attempt; it does not certify the content.

When `--summary` is enabled, its output is another model-generated artifact
influenced by the untrusted input. Do not pass it to privileged systems without
the same validation and containment used for the original content.

A downstream process in a shell pipeline is started before `honeyprompt`
finishes inspecting. On detection it receives EOF without content. Ensure that
the downstream command treats empty input as a no-op, and use `set -o pipefail`
so the pipeline preserves `honeyprompt`'s non-zero status.

Tool-call evidence on stderr can include attacker-controlled names or arguments.
Treat logs as untrusted data and escape them before displaying them in HTML or a
terminal UI.

Evaluate `honeyprompt` with representative inputs and combine it with least
privilege, output validation, provenance controls, and approval boundaries for
high-impact systems.

## Build from source

Go 1.24 or newer is required for the CLI. Node.js 22 or newer is required for
the library. Install the Node dependencies before running combined verification
or release targets:

```sh
npm ci --prefix packages/node
```

Build for the current platform:

```sh
go build -o honeyprompt ./cmd/honeyprompt
```

Build and package Windows x86-64, Linux x86-64, macOS Intel, and macOS ARM:

```sh
make
```

Release archives and `SHA256SUMS` are written to `dist/`. Useful targets:

```sh
make build
make build-all
make package
make node-package
make test
make node-test
make verify
make clean
```

## Versioning and releases

The project follows [Semantic Versioning](https://semver.org/). `VERSION` stores
the release version without a `v` prefix. Git tags use the corresponding
`vX.Y.Z` form.

To publish a release:

1. Update `VERSION`, for example to `1.2.0`.
2. Commit and push the change to `main`.
3. Create and push the matching tag: `git tag -a v1.2.0 -m v1.2.0` and
   `git push origin v1.2.0`.

The release workflow rejects malformed tags and tags that do not match
`VERSION`. A valid tag runs tests, vetting, cross-compilation, packaging, and
checksum generation, then publishes the four binary archives and the Node.js
package tarball to a GitHub release with automatically generated release notes.

The CI workflow separately runs Go and Node.js tests, race detection, vetting,
generated-spec verification, and all four cross-compilation targets on every
push to `main` and on every pull request.

## License

[MIT](LICENSE)
