import { execFile } from "node:child_process";
import type { InspectOptions, InspectionResult, ToolCall } from "./index.js";

// Use the same binary as the filter so the MCP server and all isolation
// checks stay identical. Only parsed evidence is exposed to the caller.
export async function inspectCLI(
  input: string,
  options: InspectOptions,
): Promise<InspectionResult> {
  const provider = options.provider;
  if (provider !== "chatgpt" && provider !== "codex" && provider !== "claude") {
    throw new TypeError("provider must be openai, chatgpt, codex or claude");
  }
  for (const key of ["client", "apiKey", "baseURL", "organization", "project", "maxRetries", "maxOutputTokens"] as const) {
    if (options[key] !== undefined) throw new TypeError(`${key} requires provider openai`);
  }
  const args = ["--provider", provider, "--summary"];
  if (options.model !== undefined) args.push("--model", options.model);
  if (options.reasoningEffort !== undefined) args.push("--reasoning-effort", options.reasoningEffort);
  if (options.maxToolRounds !== undefined) args.push("--max-tool-rounds", String(options.maxToolRounds));
  if (options.timeoutMs !== undefined) {
    if (!Number.isSafeInteger(options.timeoutMs) || options.timeoutMs < 1) {
      throw new TypeError("timeoutMs must be a positive integer");
    }
    args.push("--timeout", `${options.timeoutMs}ms`);
  }

  return new Promise((resolve, reject) => {
    const child = execFile(
      options.cliPath ?? "honeyprompt", args,
      { encoding: "utf8", maxBuffer: 8 << 20, signal: options.signal },
      (error, stdout, stderr) => {
        const toolCalls: ToolCall[] = [];
        for (const line of stderr.split("\n")) {
          if (!line.startsWith("{")) continue;
          try {
            const call = JSON.parse(line);
            if (call.type === "tool_call" && typeof call.name === "string") {
              toolCalls.push({ callId: call.call_id ?? "", name: call.name, arguments: call.arguments });
            }
          } catch {
            // Diagnostics are not part of the evidence protocol.
          }
        }
        if (toolCalls.length > 0) {
          const result = { status: "injection" as const, toolCalls };
          if (error?.code === 1 && !stderr.includes("\nhoneyprompt:")) return resolve(result);
          return resolve({ ...result, incomplete: true, completionError: {
            name: "HoneypromptOperationalError", message: "CLI inspection interrupted",
          } });
        }
        if (error || stderr || !stdout.trim() || options.signal?.aborted) {
          const message = error?.code === "ENOENT"
            ? "Install the honeyprompt CLI on PATH or set cliPath"
            : `${provider} inspection failed, check CLI version, login and model`;
          return reject(new Error(message));
        }
        resolve({ status: "clean", input, summary: stdout, toolCalls: [] });
      },
    );
    // An early configuration error can close stdin before the write completes.
    child.stdin?.on("error", reject);
    child.stdin?.end(input);
  });
}
