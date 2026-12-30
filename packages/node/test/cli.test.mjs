import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { guard, inspect, HoneypromptOperationalError, PromptInjectionDetectedError } from "../dist/index.js";

test("CLI providers validate options and fail closed without a binary", async () => {
  await assert.rejects(inspect("text", { provider: "unknown" }), TypeError);
  await assert.rejects(inspect("text", { provider: "codex", apiKey: "secret" }), TypeError);
  await assert.rejects(inspect("text", { provider: "claude", timeoutMs: 0 }), TypeError);
  await assert.rejects(inspect("text", {
    provider: "chatgpt", cliPath: join(tmpdir(), "missing-honeyprompt-binary"),
  }), HoneypromptOperationalError);
});

test("CLI providers preserve stdin, evidence and exit status", { skip: process.platform === "win32" }, async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "honey-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const cliPath = join(dir, "test binary");
  await writeFile(cliPath, `#!/usr/bin/env node
const input = require("node:fs").readFileSync(0, "utf8");
const args = process.argv.slice(2);
if (input !== "some input\\n" || args[0] !== "--provider" || args[2] !== "--summary") process.exit(2);
if (args[1] === "chatgpt") console.log("summary");
if (args[1] === "codex") {
  console.error(JSON.stringify({type:"tool_call",call_id:"c1",name:"run_shell",arguments:{content:"cmd"}}));
  if (args.includes("--model")) console.error("honeyprompt: failed later");
  process.exitCode = 1;
}
if (args[1] === "claude") process.exit(2);
`, { mode: 0o700 });
  const input = "some input\n";
  const clean = await inspect(input, { cliPath, provider: "chatgpt" });
  assert.deepEqual(clean, { status: "clean", input, summary: "summary\n", toolCalls: [] });
  const detection = await inspect(input, { cliPath, provider: "codex" });
  assert.deepEqual(detection.toolCalls, [{ callId: "c1", name: "run_shell", arguments: {content:"cmd"} }]);
  assert.equal(detection.incomplete, undefined);
  const partial = await inspect(input, { cliPath, provider: "codex", model: "test" });
  assert.equal(partial.incomplete, true);
  await assert.rejects(guard(input, { cliPath, provider: "codex" }), PromptInjectionDetectedError);
  await assert.rejects(guard(input, { cliPath, provider: "claude" }), HoneypromptOperationalError);
});
