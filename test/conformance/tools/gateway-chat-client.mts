import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { createRequire } from "node:module";
import OpenAI from "openai";
import { Agent } from "undici";
import Ajv from "ajv";
import type { Config } from "./common.mts";
import type { SDKResult } from "./gateway-sdk-result.mts";
import { officialResponseLimit } from "./official-profile.mts";

const chatTimeoutMs = 15_000;
const defaultRecordingTokens = 32;
const recordingMaxCompletionTokens = 128;
const recordingMaxPromptBytes = 1_024;
const recordingConfigKeys = new Set(["model", "prompt", "messages", "system", "operation", "maxRetries", "responseFormat", "providerOptions", "tools", "stopWhenStepCount"]);

export interface DriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
  reportFirstEvent?: boolean;
  full?: boolean;
  captureWire?: boolean;
  verbatimHistory?: boolean;
}

export type ChatFailure =
  | { kind: "http"; status: number }
  | { kind: "transport" | "timeout" | "canceled" | "protocol" };

interface ChatWire {
  status: number;
  contentType: string;
  body: string;
}

export interface ChatCapture {
  id: string;
  model: string;
  created: number;
  choices: { index: number; text: string; tools: { id: string; name: string; arguments: string }[] }[];
  finishes: { index: number; reason: string }[];
  usage: { prompt: number; completion: number; total: number }[];
  completed: boolean;
  error?: ChatFailure;
  sdk?: SDKResult;
  wire?: ChatWire;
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
  assert.ok((config.prompt === undefined) !== (config.messages === undefined), "Chat acquisition requires exactly one prompt or message history");
  const history = config.messages ?? [{ role: "user", content: config.prompt }];
  assert.ok(Array.isArray(history) && history.length >= 1 && history.length <= 6 && history.at(-1)?.role === "user",
    "Chat acquisition requires bounded text history ending with a user message");
  const messages = [...(config.system === undefined ? [] : [{ role: "system", content: config.system }]), ...history];
  for (const item of messages) {
    assert.ok(item && ["system", "user", "assistant"].includes(item.role) && typeof item.content === "string" && item.content.trim() &&
      Object.keys(item).every(key => key === "role" || key === "content") && !/\$\{/.test(item.content) &&
      Buffer.byteLength(item.content, "utf8") <= recordingMaxPromptBytes, "Chat acquisition requires bounded plain text without environment placeholders");
  }
  const native = config.providerOptions?.["openai-compatible"];
  assert.ok(!config.providerOptions || Object.keys(config.providerOptions).every(key => key === "openai-compatible"), "unsupported Chat recording provider options");
  assert.ok(!native || Object.keys(native).every(key => key === "max_tokens"), "unsupported Chat recording options");
  const limit = native?.max_tokens ?? defaultRecordingTokens;
  assert.ok(typeof limit === "number" && Number.isSafeInteger(limit) && limit > 0 && limit <= recordingMaxCompletionTokens,
    "Chat recording token cap is out of bounds");
  const shape = config.responseFormat;
  if (shape !== undefined) assert.ok(shape !== null && typeof shape === "object" && !Array.isArray(shape) &&
    shape.type === "json" && typeof shape.name === "string" && /^[\w-]{1,64}$/.test(shape.name) &&
    shape.schema && typeof shape.schema === "object" && !Array.isArray(shape.schema) &&
    (shape.description === undefined || typeof shape.description === "string") && shape.outputMode === undefined && shape.choices === undefined,
  "unsupported Chat recording response format");
  const tools = Object.entries(config.tools ?? {});
  const turns = chatExchangeCount(config);
  const continuation = turns > 1;
  assert.ok(continuation ? stream && tools.length > 0 && tools.length <= 3 && shape === undefined : tools.length === 0,
    "official Chat tool recordings require streaming and one to three declared functions");
  const declarations = tools.map(([name, tool]) => {
    assert.ok(/^[\w-]{1,64}$/.test(name) && tool && typeof tool === "object" && typeof tool.description === "string" &&
      tool.inputSchema && typeof tool.inputSchema === "object" && !Array.isArray(tool.inputSchema) &&
      (tool.strict === undefined || typeof tool.strict === "boolean") &&
      Object.keys(tool).every(key => key === "description" || key === "inputSchema" || key === "strict"), "invalid Chat function declaration");
    return { type: "function", function: { name, description: tool.description, parameters: tool.inputSchema, strict: tool.strict ?? false } };
  });
  const request = {
    model: config.model,
    messages,
    ...(stream ? { stream: true, stream_options: { include_usage: true } } : {}),
    ...(shape ? { response_format: { type: "json_schema", json_schema: {
      name: shape.name, ...(shape.description ? { description: shape.description } : {}), schema: shape.schema, strict: true,
    } } } : {}),
    ...(continuation ? { tools: declarations, tool_choice: "required", parallel_tool_calls: declarations.length > 1 } : {}),
    store: false,
    max_tokens: limit,
  } satisfies Record<string, unknown>;
  assert.ok(Buffer.byteLength(JSON.stringify(request), "utf8") <= 4_096, "Chat recording request exceeded the configured byte limit");
  return request;
}

export function chatExchangeCount(config: Config) {
  const count = config.stopWhenStepCount ?? 1;
  assert.ok(Number.isSafeInteger(count) && count >= 1 && count <= 4, "Chat recording allows one to four exchanges");
  return count;
}

export function continueChatRequest(config: Config, previous: Record<string, unknown>, capture: ChatCapture, final: boolean) {
  checkChatCapture(capture, true);
  const [choice] = capture.choices;
  const declared = Object.keys(config.tools ?? {});
  assert.deepEqual(choice.tools.map(call => call.name).sort(), declared.sort(), "Chat function turn did not call each declared function once");
  assert.equal(new Set(choice.tools.map(call => call.id)).size, choice.tools.length, "Chat function call IDs must be unique");
  const calls = choice.tools.map(call => {
    assert.ok(call.id && Object.hasOwn(config.tools ?? {}, call.name) && Buffer.byteLength(call.arguments, "utf8") <= 1_024,
      "Chat function call does not match its declaration");
    const parsed = JSON.parse(call.arguments) as Record<string, unknown>;
    checkChatSchema(config.tools![call.name].inputSchema, parsed, "invalid Chat function arguments");
    const last = (previous.messages as { role: string; content?: string }[]).at(-1);
    if (chatExchangeCount(config) > 2 && last?.role === "tool") {
      assert.equal(parsed.prior_receipt, JSON.parse(last.content!).receipt, "dependent Chat function argument must use the preceding tool receipt");
    }
    const args = JSON.stringify(parsed);
    const receipt = createHash("sha256").update(args).digest("hex").slice(0, 8);
    return { call: { id: call.id, type: "function", function: { name: call.name, arguments: args } },
      result: { role: "tool", tool_call_id: call.id, content: JSON.stringify({ args: parsed, receipt }) } };
  });
  const request = { ...previous, tool_choice: final ? "none" : "required", messages: [
    ...previous.messages as unknown[],
    { role: "assistant", content: choice.text || null, tool_calls: calls.map(item => item.call) },
    ...calls.map(item => item.result).reverse(),
  ] };
  assert.ok(Buffer.byteLength(JSON.stringify(request), "utf8") <= 4_096, "Chat continuation exceeded the configured byte limit");
  return request;
}

export function checkChatSchema(schema: object, value: unknown, message: string) {
  const validate = new Ajv().compile(schema);
  assert.ok(!("$async" in validate && validate.$async), "async schemas are not supported for Chat recording or replay");
  assert.equal(validate(value), true, message);
}

export async function runChatExchanges(config: Config, request: Record<string, unknown>, invoke: (request: Record<string, unknown>) => Promise<ChatCapture>) {
  const count = chatExchangeCount(config);
  const captures: ChatCapture[] = [];
  for (let i = 0; i < count; i++) {
    const capture = await invoke(request);
    captures.push(capture);
    if (i + 1 < count) request = continueChatRequest(config, request, capture, i + 2 === count);
  }
  return count === 1 ? captures[0] : captures;
}

export function checkChatCapture(value: unknown, tool = false): asserts value is ChatCapture {
  assert.ok(value && typeof value === "object", "invalid Chat SDK driver capture");
  const capture = value as ChatCapture;
  assert.equal(capture.error, undefined, "Chat SDK stream error");
  assert.equal(capture.completed, true, "Chat SDK did not complete");
  assert.ok(typeof capture.id === "string" && capture.id && typeof capture.model === "string" && capture.model &&
    Number.isSafeInteger(capture.created) && capture.created > 0, "missing native response identity");
  assert.ok(Array.isArray(capture.choices) && capture.choices.length === 1, "expected one assembled Chat choice");
  assert.ok(Array.isArray(capture.finishes) && capture.finishes.length === 1, "expected one Chat terminal choice");
  assert.ok(Array.isArray(capture.usage) && capture.usage.length === 1, "expected one Chat usage result");
  const [choice] = capture.choices;
  assert.ok(choice?.index === 0 && typeof choice.text === "string" && Array.isArray(choice.tools) &&
    (tool ? choice.tools.length > 0 && choice.tools.length <= 3 : choice.text.trim() && !choice.tools.length), "unexpected Chat choice content");
  const [terminal] = capture.finishes;
  assert.ok(terminal?.index === choice.index && (tool ? terminal.reason === "tool_calls" : terminal.reason === "stop" || terminal.reason === "length"),
    "unexpected Chat terminal reason");
  const { prompt, completion, total } = capture.usage[0];
  assert.ok([prompt, completion, total].every(n => Number.isSafeInteger(n) && n >= 0) && total === prompt + completion, "invalid Chat usage");
}

function chatFailure(error: unknown, signal: AbortSignal, deadline: AbortSignal): ChatFailure {
  if (signal.aborted) return { kind: "canceled" };
  if (deadline.aborted || error instanceof OpenAI.APIConnectionTimeoutError) return { kind: "timeout" };
  if (error instanceof OpenAI.APIConnectionError) return { kind: "transport" };
  if (error instanceof OpenAI.APIError && typeof error.status === "number") return { kind: "http", status: error.status };
  return { kind: "protocol" };
}

async function captureChatWire(response: Response): Promise<ChatWire> {
  const reader = response.body?.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  if (reader) {
    try {
      while (size <= officialResponseLimit) {
        const { value, done } = await reader.read();
        if (done) break;
        const part = value.subarray(0, officialResponseLimit + 1 - size);
        size += part.length;
        chunks.push(part);
      }
    } finally {
      void reader.cancel().catch(() => {});
    }
  }
  return { status: response.status, contentType: response.headers.get("content-type") ?? "", body: Buffer.concat(chunks).toString("base64") };
}

export async function captureChat({ baseURL, token, request, full, captureWire }: DriverInput, signal: AbortSignal, firstEvent?: () => void): Promise<ChatCapture> {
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
  const sdk: SDKResult | undefined = full ? { events: [] } : undefined;
  const result: ChatCapture = { id: "", model: "", created: 0, choices: [], finishes: [], usage: [], completed: false, ...(sdk && { sdk }) };
  const choices = new Map<number, { text: string; tools: Map<number, ChatCapture["choices"][number]["tools"][number]> }>();
  const finished = new Set<number>();
  let wire: Promise<ChatWire | undefined> | undefined;
  try {
    invocation.throwIfAborted();
    const client = new OpenAI({
      baseURL: endpoint.href, apiKey: token, adminAPIKey: null, organization: null, project: null, webhookSecret: null,
      maxRetries: 0, timeout: chatTimeoutMs, logLevel: "off", fetchOptions: { dispatcher, redirect: "error" },
      ...(captureWire && { fetch: async (...args: Parameters<typeof fetch>) => {
        const response = await fetch(...args);
        wire = captureChatWire(response.clone()).catch(() => undefined);
        return response;
      } }),
    });
    if (streaming !== true) {
      const response = await client.chat.completions.create({ ...request, model, messages }, { signal: invocation });
      if (sdk) sdk.result = response;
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
    const params = { ...request, model, messages, stream: true as const };
    const fullStream = sdk && client.chat.completions.stream(params, { signal: invocation })
      .on("chunk", chunk => sdk.events.push(structuredClone(chunk)));
    const stream = fullStream ?? await client.chat.completions.create(params, { signal: invocation });
    for await (const chunk of stream) {
      firstEvent?.();
      firstEvent = undefined;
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
    if (sdk && fullStream) sdk.result = await fullStream.finalChatCompletion();
    invocation.throwIfAborted();
    result.completed = true;
  } catch (error) {
    result.error = chatFailure(error, signal, deadline);
  } finally {
    if (wire) result.wire = await wire;
    await dispatcher.destroy();
  }
  if (streaming === true) {
    result.choices = [...choices].sort(([a], [b]) => a - b).map(([index, { text, tools }]) => ({
      index, text, tools: [...tools].sort(([a], [b]) => a - b).map(([, tool]) => tool),
    }));
  }
  return result;
}
