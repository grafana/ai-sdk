import assert from "node:assert/strict";
import { createRequire } from "node:module";
import OpenAI from "openai";
import { Agent } from "undici";
import type { Config } from "./common.mts";

const chatTimeoutMs = 15_000;
const recordingMaxCompletionTokens = 32;
const recordingMaxPromptBytes = 1_024;
const recordingConfigKeys = new Set(["model", "prompt", "operation", "maxRetries", "responseFormat", "providerOptions"]);

export interface DriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
}

export type ChatFailure =
  | { kind: "http"; status: number }
  | { kind: "transport" | "timeout" | "canceled" | "protocol" };

export interface ChatCapture {
  id: string;
  model: string;
  created: number;
  choices: { index: number; text: string; tools: { id: string; name: string; arguments: string }[] }[];
  finishes: { index: number; reason: string }[];
  usage: { prompt: number; completion: number; total: number }[];
  completed: boolean;
  error?: ChatFailure;
}

export function verifyChatReferenceVersion(version: string) {
  const installed = createRequire(import.meta.url)("openai/version").VERSION;
  assert.equal(installed, version, "installed official OpenAI client must match the manifest pin");
}

export function chatRequestForRecording(config: Config) {
  for (const key of Object.keys(config)) assert.ok(recordingConfigKeys.has(key), `unsupported Chat recording config field: ${key}`);
  assert.ok(config.operation === undefined || config.operation === "stream" || config.operation === "generate", "unsupported Chat recording operation");
  const stream = config.operation !== "generate";
  assert.ok(config.maxRetries === undefined || config.maxRetries === 0, "Chat acquisition does not retry");
  assert.ok(typeof config.model === "string" && config.model.trim(), "Chat acquisition requires a model");
  assert.ok(typeof config.prompt === "string" && config.prompt.trim(), "Chat acquisition requires a public text prompt");
  assert.ok(!/\$\{/.test(config.prompt) && Buffer.byteLength(config.prompt, "utf8") <= recordingMaxPromptBytes,
    "Chat acquisition requires a bounded prompt without environment placeholders");
  const native = config.providerOptions?.["openai-compatible"];
  assert.ok(!config.providerOptions || Object.keys(config.providerOptions).every(key => key === "openai-compatible"), "unsupported Chat recording provider options");
  assert.ok(!native || Object.keys(native).every(key => key === "max_tokens"), "unsupported Chat recording options");
  const limit = native?.max_tokens ?? recordingMaxCompletionTokens;
  assert.ok(typeof limit === "number" && Number.isSafeInteger(limit) && limit > 0 && limit <= recordingMaxCompletionTokens,
    "Chat recording token cap is out of bounds");
  const shape = config.responseFormat;
  if (shape !== undefined) assert.ok(shape !== null && typeof shape === "object" && !Array.isArray(shape) &&
    shape.type === "json" && typeof shape.name === "string" && /^[\w-]{1,64}$/.test(shape.name) &&
    shape.schema && typeof shape.schema === "object" && !Array.isArray(shape.schema) &&
    (shape.description === undefined || typeof shape.description === "string") && shape.outputMode === undefined && shape.choices === undefined,
  "unsupported Chat recording response format");
  const request = {
    model: config.model,
    messages: [{ role: "user", content: config.prompt }],
    ...(stream ? { stream: true, stream_options: { include_usage: true } } : {}),
    ...(shape ? { response_format: { type: "json_schema", json_schema: {
      name: shape.name, ...(shape.description ? { description: shape.description } : {}), schema: shape.schema, strict: true,
    } } } : {}),
    store: false,
    max_tokens: limit,
  } satisfies Record<string, unknown>;
  assert.ok(Buffer.byteLength(JSON.stringify(request), "utf8") <= 4_096, "Chat recording request exceeded the configured byte limit");
  return request;
}

function chatFailure(error: unknown, signal: AbortSignal, deadline: AbortSignal): ChatFailure {
  if (signal.aborted) return { kind: "canceled" };
  if (deadline.aborted || error instanceof OpenAI.APIConnectionTimeoutError) return { kind: "timeout" };
  if (error instanceof OpenAI.APIConnectionError) return { kind: "transport" };
  if (error instanceof OpenAI.APIError && typeof error.status === "number") return { kind: "http", status: error.status };
  return { kind: "protocol" };
}

export async function captureChat({ baseURL, token, request }: DriverInput, signal: AbortSignal): Promise<ChatCapture> {
  const loopbackError = "Chat SDK requires a loopback recording or replay endpoint";
  assert.ok(typeof baseURL === "string" && URL.canParse(baseURL) && !/[?#]/.test(baseURL), loopbackError);
  const endpoint = new URL(baseURL);
  assert.ok(endpoint.protocol === "http:" && endpoint.hostname === "127.0.0.1" && endpoint.port &&
    !endpoint.username && !endpoint.password, loopbackError);
  assert.ok(typeof token === "string" && token.trim(), "Chat SDK requires a credential");
  const { model, messages, stream: streaming } = request;
  assert.ok(typeof model === "string" && model && Array.isArray(messages) && messages.length, "Chat SDK requires a model and messages");
  assert.ok(streaming === true || streaming === false || streaming === undefined, "invalid Chat SDK request mode");
  assert.ok(!process.env.OPENAI_CUSTOM_HEADERS, "Chat SDK does not accept ambient custom headers");
  const dispatcher = new Agent();
  const deadline = AbortSignal.timeout(chatTimeoutMs);
  const invocation = AbortSignal.any([signal, deadline]);
  const result: ChatCapture = { id: "", model: "", created: 0, choices: [], finishes: [], usage: [], completed: false };
  const choices = new Map<number, { text: string; tools: Map<number, ChatCapture["choices"][number]["tools"][number]> }>();
  const finished = new Set<number>();
  try {
    invocation.throwIfAborted();
    const client = new OpenAI({
      baseURL: endpoint.href, apiKey: token, adminAPIKey: null, organization: null, project: null, webhookSecret: null,
      maxRetries: 0, timeout: chatTimeoutMs, logLevel: "off", fetchOptions: { dispatcher, redirect: "error" },
    });
    if (streaming !== true) {
      const response = await client.chat.completions.create({ ...request, model, messages }, { signal: invocation });
      result.id = response.id;
      result.model = response.model;
      result.created = response.created;
      for (const choice of response.choices) {
        result.choices.push({ index: choice.index, text: choice.message.content ?? "", tools: (choice.message.tool_calls ?? []).map(call => {
          if (call.type !== "function") throw new Error("unsupported Chat tool call type");
          return { id: call.id, name: call.function.name, arguments: call.function.arguments };
        }) });
        result.finishes.push({ index: choice.index, reason: choice.finish_reason });
      }
      if (response.usage) {
        const { prompt_tokens: prompt, completion_tokens: completion, total_tokens: total } = response.usage;
        result.usage.push({ prompt, completion, total });
      }
      invocation.throwIfAborted();
      result.completed = true;
      return result;
    }
    const stream = await client.chat.completions.create(
      { ...request, model, messages, stream: streaming },
      { signal: invocation },
    );
    for await (const chunk of stream) {
      if (result.usage.length) throw new Error("Chat data followed terminal usage");
      if (!result.id) Object.assign(result, { id: chunk.id, model: chunk.model, created: chunk.created });
      if (chunk.id !== result.id || chunk.model !== result.model || chunk.created !== result.created) throw new Error("Chat response identity changed within a stream");
      if (chunk.usage) {
        if (chunk.choices.length || !result.finishes.length) throw new Error("Chat usage must follow the terminal choice");
        const { prompt_tokens: prompt, completion_tokens: completion, total_tokens: total } = chunk.usage;
        result.usage.push({ prompt, completion, total });
      }
      for (const { index, delta, finish_reason: reason } of chunk.choices) {
        if (finished.has(index)) throw new Error("Chat choice data followed its terminal reason");
        let choice = choices.get(index);
        if (!choice) choices.set(index, choice = { text: "", tools: new Map() });
        choice.text += delta.content ?? "";
        for (const part of delta.tool_calls ?? []) {
          let call = choice.tools.get(part.index);
          if (!call) choice.tools.set(part.index, call = { id: "", name: "", arguments: "" });
          call.id += part.id ?? "";
          call.name += part.function?.name ?? "";
          call.arguments += part.function?.arguments ?? "";
        }
        if (reason) {
          finished.add(index);
          result.finishes.push({ index, reason });
        }
      }
    }
    invocation.throwIfAborted();
    result.completed = true;
  } catch (error) {
    result.error = chatFailure(error, signal, deadline);
  } finally {
    await dispatcher.destroy();
  }
  result.choices = [...choices].sort(([a], [b]) => a - b).map(([index, { text, tools }]) => ({
    index, text, tools: [...tools].sort(([a], [b]) => a - b).map(([, tool]) => tool),
  }));
  return result;
}
