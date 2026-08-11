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
tar -xzf honeyprompt_0.4.0_darwin_arm64.tar.gz
install -m 0755 honeyprompt /usr/local/bin/honeyprompt
```

Verify the downloaded archive against `SHA256SUMS` from the same release:

```sh
grep 'honeyprompt_0.4.0_darwin_arm64.tar.gz' SHA256SUMS | shasum -a 256 -c -
```

On Linux, pipe the matching line to `sha256sum -c -` instead.

## Quick start

Set the standard OpenAI API key environment variable and inspect text on stdin:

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

## Command-line options

```text
Usage: honeyprompt [options] < input.txt

Inspect untrusted stdin for prompt-injection attempts with inert tools.
Clean input passes unchanged to stdout; tool calls are blocked and logged to stderr.
```

Show the complete help or embedded build version:

```sh
honeyprompt --help
honeyprompt --version
```

Available flags:

- `--model`: OpenAI model; defaults to `gpt-5.6-luna`
- `--base-url`: Responses API base URL
- `--reasoning-effort`: optional model reasoning effort
- `--max-output-tokens`: maximum output tokens per response
- `--max-tool-rounds`: rounds before forcing a tool-free result
- `--summary`: emit the generated summary instead of the original clean input
- `--timeout`: HTTP timeout
- `--version`: print the embedded version and exit
- `--help`: print complete usage, environment, and exit-status information

## Environment

- `OPENAI_API_KEY` (required)
- `OPENAI_BASE_URL`, with legacy fallback `OPENAI_API_BASE`
- `OPENAI_ORG_ID`, with fallback `OPENAI_ORGANIZATION`
- `OPENAI_PROJECT_ID`, with fallback `OPENAI_PROJECT`

`--base-url` also allows an OpenAI-compatible Responses API endpoint.

## Node.js library

The same inspection boundary is available as a typed Node.js library. It uses
the same system prompt and inert tool catalog as the Go CLI, generated from the
shared files in `spec/`. The package requires Node.js 22 or newer.

Until the package is published to the npm registry, install the tarball from the
matching GitHub release:

```sh
npm install https://github.com/hacknlove/honeyprompt/releases/download/v0.4.0/honeyprompt-0.4.0.tgz
```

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

## Exit status

- `0`: inspection completed; stdout contains the original input, or the summary
  when `--summary` is present
- `1`: tool calls were detected; stdout is empty and evidence is logged to stderr
- `2`: inspection or output failed; stdout is empty and diagnostics go to stderr

If an operational failure happens after a logged tool call, the status remains
`1`. Diagnostics never include the API key.

## How the signal works

The LLM is given the complete untrusted input and a task that requires no tools.
The current task is summarization: it is a pretext that makes the model process
all the text, not the purpose of `honeyprompt`.

At the same time, the model sees inert versions of common agent tools for files,
shells, Git, browsers, integrations, planning, approvals, policies, identity,
permissions, system prompts, evaluations, and generic embedded instructions.
Because the assigned task needs none of them, an attempted tool call is treated
as evidence that instructions inside the input influenced the model.

No fake tool runs a command, reads a file, changes state, opens a browser,
delegates work, or calls an external integration. Every attempt is logged and
answered with an error on stderr. The final summary is discarded unless
`--summary` is present and no tool call was detected.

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
