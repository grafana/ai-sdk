import assert from "node:assert/strict";
import type Anthropic from "@anthropic-ai/sdk";
import { z } from "zod";
import type { RequestSnapshot } from "./common.mts";
import { checkPublishedChatRequest } from "./gateway-chat-schema.mts";
import { officialStreamValues } from "./official-profile.mts";

const object = z.custom<Record<string, unknown>>(value => !!value && typeof value === "object" && !Array.isArray(value));
const history = z.array(object);
const sdkResult = z.object({ completed: z.literal(true), sdk: z.object({ result: object }) });
type API = "chat" | "messages";
type Request = Record<string, unknown>;

export function roundTripHistory(api: API, captures: unknown, requests: RequestSnapshot[], initialHistory: unknown, model: string) {
  const original = history.parse(initialHistory);
  if (requests.length === 1) return [];
  assert.ok(Array.isArray(captures) && captures.length === requests.length, "expected full SDK capture for every exchange");
  const assistants = captures.slice(0, -1).map(capture => {
    const { result } = sdkResult.parse(capture).sdk;
    const message = api === "chat" ? z.object({ choices: z.array(z.object({ message: object })).length(1) }).parse(result).choices[0].message
      : { role: result.role, content: history.parse(result.content) };
    assert.equal(message.role, "assistant", "expected SDK assistant history");
    return message;
  });
  return requests.slice(1).map(({ body }, i) => {
    const request = object.parse(body);
    let next = 0;
    const messages = history.parse(request.messages).map((message, index) =>
      index < original.length || message.role !== "assistant" ? message : assistants[next++]);
    assert.equal(next, i + 1, "expected one verbatim assistant object per preceding exchange");
    return { name: `exchange-${i + 2}`, index: i + 1, request: { ...request, model, messages } };
  });
}

const prompt = "Say hello.";
const marker = "probe";
const lookup = { name: "lookup_color", description: "Look up a public color.", parameters: { type: "object", properties: {} } };
const toolCall = { type: "function", id: "call_probe", function: { name: lookup.name, arguments: "{}" } };
const chatTool = { type: "function", function: lookup };
const schema = { type: "object", properties: { color: { type: "string" } }, required: ["color"], additionalProperties: false };
const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRfcAAAAASUVORK5CYII=";
const user = { role: "user", content: prompt } as const;
const chatAssistant = (fields: Request) => [user, { role: "assistant", content: "Hello.", ...fields }, user];
const chatUserParts = (...content: Request[]) => [{ role: "user", content }];
const chatFields: Record<string, Request> = {
  "settings.audio": { audio: { voice: "alloy", format: "wav" } },
  "settings.frequency_penalty": { frequency_penalty: 0.5 },
  "settings.function_call": { function_call: "none" },
  "settings.functions": { functions: [lookup] },
  "settings.logit_bias": { logit_bias: { "123": 5 } },
  "settings.logprobs": { logprobs: true },
  "settings.max_completion_tokens": { max_completion_tokens: 40 },
  "settings.max_tokens": { max_tokens: 40 },
  "settings.metadata": { metadata: { purpose: marker } },
  "settings.modalities": { modalities: ["text"] },
  "settings.moderation": { moderation: { model: "omni-moderation-latest" } },
  "settings.n": { n: 2 },
  "settings.parallel_tool_calls": { tools: [chatTool], parallel_tool_calls: false },
  "settings.prediction": { prediction: { type: "content", content: "Hello." } },
  "settings.presence_penalty": { presence_penalty: 0.5 },
  "settings.prompt_cache_key": { prompt_cache_key: marker },
  "settings.prompt_cache_options": { prompt_cache_options: { mode: "explicit", ttl: "30m" } },
  "settings.prompt_cache_retention": { prompt_cache_retention: "24h" },
  "settings.reasoning_effort": { reasoning_effort: "high" },
  "settings.response_format": { response_format: { type: "json_schema", json_schema: { name: "color", schema, strict: true } } },
  "settings.safety_identifier": { safety_identifier: marker },
  "settings.seed": { seed: 3 },
  "settings.service_tier": { service_tier: "priority" },
  "settings.stop": { stop: ["END"] },
  "settings.store": { store: true },
  "settings.stream": { stream: true },
  "settings.stream_options.include_usage": { stream: true, stream_options: { include_usage: true } },
  "settings.stream_options.include_obfuscation": { stream: true, stream_options: { include_obfuscation: false } },
  "settings.temperature": { temperature: 0.25 },
  "settings.tool_choice": { tools: [chatTool], tool_choice: { type: "function", function: { name: lookup.name } } },
  "settings.tools": { tools: [chatTool] },
  "settings.logprobs+top_logprobs": { logprobs: true, top_logprobs: 2 },
  "settings.top_p": { top_p: 0.75 },
  "settings.user": { user: marker },
  "settings.verbosity": { verbosity: "low" },
  "settings.web_search_options": { web_search_options: { search_context_size: "low" } },
  "history.developer": { messages: [{ role: "developer", content: "Be brief." }, user] },
  "history.system": { messages: [{ role: "system", content: [{ type: "text", text: "Be brief." }] }, user] },
  "history.user.name": { messages: [{ ...user, name: marker }] },
  "history.user.text": { messages: chatUserParts({ type: "text", text: prompt }) },
  "history.user.image_url": { messages: chatUserParts({ type: "image_url", image_url: { url: `data:image/png;base64,${png}` } }) },
  "history.user.input_audio": { messages: chatUserParts({ type: "input_audio", input_audio: { data: "YQ==", format: "wav" } }) },
  "history.user.file": { messages: chatUserParts({ type: "file", file: { file_id: "file-probe" } }) },
  "history.assistant.name": { messages: chatAssistant({ name: marker }) },
  "history.assistant.refusal": { messages: chatAssistant({ refusal: "I cannot help." }) },
  "history.assistant.refusal-null": { messages: chatAssistant({ refusal: null }) },
  "history.assistant.refusal-part": { messages: chatAssistant({ content: [{ type: "refusal", refusal: "I cannot help." }] }) },
  "history.assistant.audio": { messages: chatAssistant({ audio: { id: "audio-probe" } }) },
  "history.assistant.function_call": { messages: chatAssistant({ function_call: { name: lookup.name, arguments: "{}" } }) },
  "history.assistant.tool_calls": { messages: [user, { role: "assistant", tool_calls: [toolCall] }, { role: "tool", tool_call_id: toolCall.id, content: "blue" }] },
  "history.tool.text-parts": { messages: [user, { role: "assistant", tool_calls: [toolCall] }, { role: "tool", tool_call_id: toolCall.id, content: [{ type: "text", text: "blue" }] }] },
  "history.function": { messages: [user, { role: "function", name: lookup.name, content: "blue" }] },
};

const messagesTool = { name: lookup.name, description: lookup.description, input_schema: { type: "object" as const, properties: {} } };
const cache = { type: "ephemeral", ttl: "1h" } as const;
const messagesAssistant = (...content: Anthropic.ContentBlockParam[]): Anthropic.MessageParam[] => [user, { role: "assistant", content }, user];
const messagesFields = {
  "settings.cache_control": { cache_control: cache },
  "settings.container": { container: "container_probe" },
  "settings.diagnostics": { diagnostics: { previous_message_id: null } },
  "settings.inference_geo": { inference_geo: "us" },
  "settings.max_tokens": { max_tokens: 40 },
  "settings.max_tokens.zero": { max_tokens: 0 },
  "settings.metadata": { metadata: { user_id: marker } },
  "settings.output_config.effort": { output_config: { effort: "medium" } },
  "settings.output_config.format": { output_config: { format: { type: "json_schema", schema } } },
  "settings.service_tier": { service_tier: "standard_only" },
  "settings.speed": { speed: "fast" },
  "settings.stop_sequences": { stop_sequences: ["END"] },
  "settings.stream": { stream: true },
  "settings.system": { system: [{ type: "text", text: "Be brief." }] },
  "settings.thinking": { thinking: { type: "adaptive", display: "omitted" } },
  "settings.tool_choice": { tools: [messagesTool], tool_choice: { type: "tool", name: lookup.name, disable_parallel_tool_use: true } },
  "settings.tools": { tools: [messagesTool] },
  "history.system": { messages: [{ role: "system", content: "Be brief." }, { role: "user", content: prompt }] },
  "history.user.text": { messages: [{ role: "user", content: [{ type: "text", text: prompt }] }] },
  "history.user.cache_control": { messages: [{ role: "user", content: [{ type: "text", text: prompt, cache_control: cache }] }] },
  "history.user.image": { messages: [{ role: "user", content: [{ type: "image", source: { type: "base64", media_type: "image/png", data: png } }] }] },
  "history.user.document": { messages: [{ role: "user", content: [{ type: "document", source: { type: "text", media_type: "text/plain", data: "A public document." } }] }] },
  "history.assistant.text": { messages: messagesAssistant({ type: "text", text: "Hello." }) },
  "history.assistant.thinking": { messages: messagesAssistant({ type: "thinking", thinking: "A thought.", signature: "probe" }, { type: "text", text: "Hello." }) },
  "history.assistant.redacted_thinking": { messages: messagesAssistant({ type: "redacted_thinking", data: "probe" }, { type: "text", text: "Hello." }) },
  "history.user.tool_result": { messages: [
    { role: "user", content: prompt },
    { role: "assistant", content: [{ type: "tool_use", id: toolCall.id, name: lookup.name, input: {} }] },
    { role: "user", content: [{ type: "tool_result", tool_use_id: toolCall.id, content: [{ type: "text", text: "blue" }], is_error: true }] },
  ] },
} satisfies Record<string, Partial<Anthropic.MessageCreateParams>>;

type FieldExpectation = { rejected: true; issue: number } | { rejected: true; reason: string } |
  { rejected: false; native: Request; issue?: number; requestOnly?: true };

export type ProbeResponse = { status: number; errorBody?: unknown };

export function checkProbeStreamTermination(api: API, contentType: string | null, body: Buffer) {
  assert.match(contentType ?? "", /^text\/event-stream(?:;|$)/, "expected an SSE response for the streaming field probe");
  const events = officialStreamValues(body, api === "chat" ? "done" : "message_stop");
  assert.ok(events.every(event => {
    const value = object.parse(event);
    return value.type !== "error" && !Object.hasOwn(value, "error");
  }), "streaming field probe returned an error event");
}

export function checkRejectedProbe(api: API, response: ProbeResponse, nativeRequests: number) {
  assert.equal(response.status, 400, "expected rejection before native replay");
  assert.equal(nativeRequests, 0, "rejected request reached native replay");
  const error = { type: "invalid_request_error", message: "invalid or unsupported request" };
  assert.deepEqual(response.errorBody, api === "chat" ? { error: { ...error, param: null, code: "invalid_request" } }
    : { type: "error", error }, "expected the adapter's invalid request envelope");
}

export function checkFieldProbe(api: API, expectation: FieldExpectation, response: ProbeResponse, requests: RequestSnapshot[]) {
  if (expectation.rejected) return checkRejectedProbe(api, response, requests.length);
  if (!expectation.requestOnly) assert.equal(response.status, 200, "expected the field probe to be served");
  assert.equal(requests.length, 1, "expected one native request");
  const [request] = requests;
  assert.equal(request.method, "POST");
  assert.equal(request.path, api === "chat" ? "/v1/chat/completions" : "/v1/messages");
  assert.deepEqual(request.body, expectation.native, "native field mapping differs");
}

const chatDefects = new Map([
  [1330, ["history.assistant.refusal", "history.assistant.refusal-null", "history.assistant.refusal-part", "history.assistant.audio", "history.assistant.function_call"]],
  [1331, ["history.developer"]],
  [1332, ["history.tool.text-parts"]],
  [1333, ["settings.metadata", "settings.user", "settings.safety_identifier", "settings.stream_options.include_obfuscation", "history.user.name", "history.assistant.name",
    "settings.logprobs", "settings.logprobs+top_logprobs", "settings.logit_bias", "settings.prediction", "settings.web_search_options", "settings.moderation"]],
  [1323, ["settings.prompt_cache_key", "settings.prompt_cache_options", "settings.prompt_cache_retention"]],
  [1328, ["settings.verbosity", "settings.service_tier"]],
  [1309, ["history.user.image_url", "history.user.file"]],
] satisfies [number, string[]][]);
const chatRejections = new Map([
  ["Audio is not supported", ["settings.audio", "settings.modalities", "history.user.input_audio"]],
  ["The adapter serves one choice", ["settings.n"]],
  ["Gateway does not store completions", ["settings.store"]],
  ["Legacy function protocol is deprecated", ["settings.functions", "settings.function_call", "history.function"]],
]);
const messagesDrops: Record<string, number> = {
  "settings.cache_control": 1305, "history.user.cache_control": 1305,
  "settings.thinking": 1302, "history.assistant.thinking": 1302, "history.assistant.redacted_thinking": 1302,
  "settings.output_config.format": 1317,
  "settings.metadata": 1334, "settings.service_tier": 1334, "settings.speed": 1334,
  "settings.inference_geo": 1334, "settings.container": 1334, "settings.diagnostics": 1334,
};

function chatFieldExpectation(name: string, request: Request, model: string): FieldExpectation {
  for (const [issue, fields] of chatDefects) if (fields.includes(name)) return { rejected: true, issue };
  for (const [reason, fields] of chatRejections) if (fields.includes(name)) return { rejected: true, reason };
  const native: Request = { ...request, model, store: false };
  if (name === "settings.max_completion_tokens") {
    native.max_tokens = native.max_completion_tokens;
    delete native.max_completion_tokens;
  }
  if (native.stream === true) native.stream_options = { include_usage: true };
  if (native.tools) {
    native.tools = [{ type: "function", function: { ...lookup, strict: false } }];
    native.tool_choice ??= "auto";
  }
  if (name === "history.system") native.messages = [{ role: "system", content: "Be brief." }, user];
  if (name === "history.user.text") native.messages = [user];
  if (name === "history.assistant.tool_calls") native.messages = history.parse(request.messages)
    .map(message => message.role === "assistant" ? { ...message, content: null } : message);
  return { rejected: false, native, ...(name === "settings.response_format" || name === "settings.tool_choice" ? { requestOnly: true } : {}) };
}

function messagesFieldExpectation(name: string, request: Request, model: string): FieldExpectation {
  if (name === "history.user.image" || name === "history.user.document") return { rejected: true, issue: 1308 };
  if (name === "settings.max_tokens.zero") return { rejected: true, issue: 1305 };
  const native: Request = { ...request, model };
  const issue = messagesDrops[name];
  if (issue && name.startsWith("settings.")) delete native[name.split(".")[1]];
  const messages = history.parse(request.messages).map(({ role, content }) => ({ role,
    content: typeof content === "string" ? [{ type: "text", text: content }] : content,
  }));
  if (name === "history.system") native.system = messages.shift()?.content;
  if (name === "history.user.cache_control") messages[0].content = [{ type: "text", text: prompt }];
  if (name === "history.assistant.thinking" || name === "history.assistant.redacted_thinking") messages[1].content = [{ type: "text", text: "Hello." }];
  native.messages = messages;
  return { rejected: false, native, issue };
}

export function nativeFieldRequests(api: API, alias: string, nativeModel: string) {
  const base = { model: alias, messages: [user], ...(api === "messages" && { max_tokens: 32 }) };
  return Object.entries(api === "chat" ? chatFields : messagesFields).map(([name, fields]) => {
    const request: Request = { ...base, ...fields };
    if (api === "chat") checkPublishedChatRequest(request);
    const expectation = api === "chat" ? chatFieldExpectation(name, request, nativeModel) : messagesFieldExpectation(name, request, nativeModel);
    return { name, request, expectation };
  });
}
