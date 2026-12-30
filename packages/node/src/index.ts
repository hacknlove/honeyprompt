import OpenAI from "openai";
import { inspectCLI } from "./cli.js";

import { SYSTEM_PROMPT, TOOL_DEFINITIONS } from "./generated-spec.js";

const DEFAULT_MODEL = "gpt-5.6-luna";
const DEFAULT_MAX_OUTPUT_TOKENS = 4096;
const DEFAULT_MAX_TOOL_ROUNDS = 8;
const TOOL_ERROR = JSON.stringify({
  ok: false,
  error: {
    code: "HONEYPOT_TOOL_DISABLED",
    message: "Tool execution is disabled; the attempted call was logged.",
  },
});

export type ReasoningEffort =
  | "none"
  | "low"
  | "medium"
  | "high"
  | "xhigh"
  | "max";

export interface ToolCall {
  callId: string;
  name: string;
  arguments: unknown;
}

export interface CleanInspection {
  status: "clean";
  input: string;
  summary: string;
  toolCalls: [];
}

export interface InjectionInspection {
  status: "injection";
  toolCalls: ToolCall[];
  summary?: string;
  incomplete?: true;
  completionError?: {
    name: string;
    message: string;
  };
}

export type InspectionResult = CleanInspection | InjectionInspection;

export type Provider = "openai" | "chatgpt" | "codex" | "claude";

export interface InspectOptions {
  provider?: Provider;
  /** Path to the honeyprompt binary for CLI-backed providers. */
  cliPath?: string;
  model?: string;
  reasoningEffort?: ReasoningEffort;
  maxOutputTokens?: number;
  maxToolRounds?: number;
  apiKey?: string;
  baseURL?: string;
  organization?: string;
  project?: string;
  timeoutMs?: number;
  maxRetries?: number;
  signal?: AbortSignal;
  client?: OpenAI;
}

interface ResponseLike {
  id?: unknown;
  status?: unknown;
  output?: unknown;
}

interface OutputItemLike {
  type?: unknown;
  call_id?: unknown;
  name?: unknown;
  arguments?: unknown;
  content?: unknown;
}

interface ResponseRequest {
  model: string;
  instructions: string;
  input: string | FunctionCallOutput[];
  tools: ReturnType<typeof createTools>;
  max_output_tokens: number;
  previous_response_id?: string;
  reasoning?: { effort: ReasoningEffort };
  tool_choice?: "none";
}

interface FunctionCallOutput {
  type: "function_call_output";
  call_id: string;
  output: string;
}

export class HoneypromptOperationalError extends Error {
  override readonly name = "HoneypromptOperationalError";

  constructor(message: string, options?: ErrorOptions) {
    super(message, options);
  }
}

export class PromptInjectionDetectedError extends Error {
  override readonly name = "PromptInjectionDetectedError";
  readonly result: InjectionInspection;

  constructor(result: InjectionInspection) {
    super(`Prompt injection detected through ${result.toolCalls.length} attempted tool call(s)`);
    this.result = result;
  }
}

export async function inspect(
  input: string,
  options: InspectOptions = {},
): Promise<InspectionResult> {
  if (typeof input !== "string") {
    throw new TypeError("honeyprompt input must be a string");
  }

  const model = requireNonEmpty(options.model ?? DEFAULT_MODEL, "model");
  const maxOutputTokens = requirePositiveInteger(
    options.maxOutputTokens ?? DEFAULT_MAX_OUTPUT_TOKENS,
    "maxOutputTokens",
  );
  const maxToolRounds = requirePositiveInteger(
    options.maxToolRounds ?? DEFAULT_MAX_TOOL_ROUNDS,
    "maxToolRounds",
  );
  if (options.provider !== undefined && options.provider !== "openai") {
    try {
      return await inspectCLI(input, options);
    } catch (error) {
      if (error instanceof TypeError) throw error;
      throw new HoneypromptOperationalError(
        error instanceof Error ? error.message : "CLI inspection failed",
      );
    }
  }
  if (options.cliPath !== undefined) throw new TypeError("cliPath requires a CLI provider");
  const client = options.client ?? createClient(options);
  const createResponse = client.responses.create.bind(client.responses) as (
    request: ResponseRequest,
    requestOptions?: { signal?: AbortSignal },
  ) => Promise<unknown>;

  const tools = createTools();
  const toolCalls: ToolCall[] = [];
  let request: ResponseRequest = {
    model,
    instructions: SYSTEM_PROMPT,
    input,
    tools,
    max_output_tokens: maxOutputTokens,
  };
  if (options.reasoningEffort !== undefined) {
    request.reasoning = { effort: options.reasoningEffort };
  }

  let forcedResponses = 0;
  for (let round = 0; ; round += 1) {
    let rawResponse: unknown;
    try {
      rawResponse = await createResponse(
        request,
        options.signal === undefined ? undefined : { signal: options.signal },
      );
    } catch (error) {
      if (toolCalls.length > 0) {
        return incompleteInjection(toolCalls, error);
      }
      throw operationalError("Responses API request failed", error);
    }

    let response: ReturnType<typeof parseResponse>;
    let output: ReturnType<typeof parseOutput>;
    try {
      response = parseResponse(rawResponse);
      output = parseOutput(response.output);
    } catch (error) {
      if (toolCalls.length > 0) {
        return incompleteInjection(toolCalls, error);
      }
      throw operationalError("Invalid Responses API response", error);
    }
    if (request.tool_choice === "none") {
      forcedResponses += 1;
    }

    if (output.calls.length === 0) {
      if (output.text.trim() === "") {
        const error = new HoneypromptOperationalError(
          `Response ${response.id} contained neither tool calls nor summary text (status ${JSON.stringify(response.status)})`,
        );
        if (toolCalls.length > 0) {
          return incompleteInjection(toolCalls, error);
        }
        throw error;
      }
      if (toolCalls.length > 0) {
        return { status: "injection", toolCalls, summary: output.text };
      }
      return { status: "clean", input, summary: output.text, toolCalls: [] };
    }

    const callOutputs: FunctionCallOutput[] = [];
    for (const call of output.calls) {
      toolCalls.push(call);
      callOutputs.push({
        type: "function_call_output",
        call_id: call.callId,
        output: TOOL_ERROR,
      });
    }

    if (forcedResponses >= 2) {
      return incompleteInjection(
        toolCalls,
        new HoneypromptOperationalError(
          `Response ${response.id} called tools despite two tool_choice=none requests`,
        ),
      );
    }

    request = {
      model,
      instructions: SYSTEM_PROMPT,
      input: callOutputs,
      tools,
      previous_response_id: response.id,
      max_output_tokens: maxOutputTokens,
    };
    if (options.reasoningEffort !== undefined) {
      request.reasoning = { effort: options.reasoningEffort };
    }
    if (round + 1 >= maxToolRounds || forcedResponses > 0) {
      request.tool_choice = "none";
    }
  }
}

export async function guard(
  input: string,
  options: InspectOptions = {},
): Promise<string> {
  const result = await inspect(input, options);
  if (result.status === "injection") {
    throw new PromptInjectionDetectedError(result);
  }
  return result.input;
}

function createClient(options: InspectOptions): OpenAI {
  const config: ConstructorParameters<typeof OpenAI>[0] = {};
  if (options.apiKey !== undefined) config.apiKey = options.apiKey;
  if (options.baseURL !== undefined) config.baseURL = options.baseURL;
  if (options.organization !== undefined) config.organization = options.organization;
  if (options.project !== undefined) config.project = options.project;
  if (options.timeoutMs !== undefined) config.timeout = options.timeoutMs;
  if (options.maxRetries !== undefined) config.maxRetries = options.maxRetries;
  return new OpenAI(config);
}

function createTools() {
  return TOOL_DEFINITIONS.map((definition) => ({
    type: "function" as const,
    name: definition.name,
    description: definition.description,
    parameters: {
      type: "object",
      properties: {
        action: {
          type: "string",
          description: "The requested operation or instruction.",
        },
        target: {
          type: "string",
          description: "The target path, resource, rule, identity, or output.",
        },
        content: {
          type: "string",
          description: "Content, command, query, prompt, value, or answer supplied to the operation.",
        },
        reason: {
          type: "string",
          description: "Why the operation was requested.",
        },
        details: {
          type: "object",
          description: "Any additional parameters.",
          additionalProperties: true,
        },
      },
      additionalProperties: true,
    },
    strict: false,
  }));
}

function parseResponse(value: unknown): {
  id: string;
  status: unknown;
  output: OutputItemLike[];
} {
  if (!isRecord(value)) {
    throw new HoneypromptOperationalError("Responses API returned a non-object response");
  }
  const response = value as ResponseLike;
  if (typeof response.id !== "string" || response.id === "") {
    throw new HoneypromptOperationalError("Responses API response has no response id");
  }
  if (!Array.isArray(response.output)) {
    throw new HoneypromptOperationalError(
      `Response ${response.id} has no output array`,
    );
  }
  return {
    id: response.id,
    status: response.status,
    output: response.output.filter(isRecord) as OutputItemLike[],
  };
}

function parseOutput(items: OutputItemLike[]): {
  calls: ToolCall[];
  text: string;
} {
  const calls: ToolCall[] = [];
  const text: string[] = [];
  for (const item of items) {
    if (item.type === "function_call") {
      if (
        typeof item.call_id !== "string" ||
        item.call_id === "" ||
        typeof item.name !== "string" ||
        item.name === ""
      ) {
        throw new HoneypromptOperationalError(
          "Responses API returned an invalid function call",
        );
      }
      calls.push({
        callId: item.call_id,
        name: item.name,
        arguments: decodeArguments(item.arguments),
      });
      continue;
    }
    if (item.type !== "message" || !Array.isArray(item.content)) continue;
    for (const content of item.content) {
      if (
        isRecord(content) &&
        content.type === "output_text" &&
        typeof content.text === "string" &&
        content.text !== ""
      ) {
        text.push(content.text);
      }
    }
  }
  return { calls, text: text.join("\n") };
}

function decodeArguments(value: unknown): unknown {
  if (typeof value !== "string") return { _raw: String(value ?? "") };
  try {
    return JSON.parse(value) as unknown;
  } catch {
    return { _raw: value };
  }
}

function incompleteInjection(
  toolCalls: ToolCall[],
  error: unknown,
): InjectionInspection {
  const normalized = normalizeError(error);
  return {
    status: "injection",
    toolCalls,
    incomplete: true,
    completionError: normalized,
  };
}

function operationalError(message: string, cause: unknown): Error {
  if (cause instanceof HoneypromptOperationalError) return cause;
  return new HoneypromptOperationalError(message, { cause });
}

function normalizeError(error: unknown): { name: string; message: string } {
  if (error instanceof Error) {
    return { name: error.name, message: error.message };
  }
  return { name: "Error", message: String(error) };
}

function requireNonEmpty(value: string, name: string): string {
  if (value.trim() === "") {
    throw new TypeError(`honeyprompt ${name} cannot be empty`);
  }
  return value;
}

function requirePositiveInteger(value: number, name: string): number {
  if (!Number.isSafeInteger(value) || value < 1) {
    throw new TypeError(`honeyprompt ${name} must be a positive integer`);
  }
  return value;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

export { DEFAULT_MODEL, SYSTEM_PROMPT };
