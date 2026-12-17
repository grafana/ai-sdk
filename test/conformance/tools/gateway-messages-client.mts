import assert from "node:assert/strict";
import { createRequire } from "node:module";
import Anthropic, { APIError, APIConnectionError, APIConnectionTimeoutError } from "@anthropic-ai/sdk";
import { Agent } from "undici";
import { z } from "zod";
import type { Config, ToolConfig } from "./common.mts";
import type { SDKResult } from "./gateway-sdk-result.mts";
import { messagesScenarioProfile } from "./gateway-messages-profile.mts";
import { anthropicMessages } from "./official-profile.mts";

export interface MessagesDriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
  reportFirstEvent?: boolean;
  full?: boolean;
}

const timeoutMs = 15_000;
const recordingMaxTokens = 32;
const recordingMaxPromptBytes = 1_024;
const recordingConfigKeys = new Set(["model", "prompt", "messages", "system", "operation", "maxRetries", "tools", "toolChoice", "stopWhenStepCount", "providerOptions"]);

export const messagesPath = anthropicMessages.path;
export const messagesAPIVersion = anthropicMessages.requestHeaders["anthropic-version"];
export const messagesRecordingModel = "claude-haiku-4-5-20251001";
const structuredToolsBeta = "structured-outputs-2025-11-13";
const recordingModels = new Set([messagesRecordingModel, "claude-sonnet-4-6"]);

export function verifyMessagesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("@anthropic-ai/sdk/version");
  assert.equal(VERSION, version, "installed official Anthropic SDK must match the manifest pin");
}

export function messagesProtocolForRequest(request: Record<string, unknown>) {
  if (!Array.isArray(request.tools) || !request.tools.length) return anthropicMessages;
  return {
    ...anthropicMessages, requestHeaders: { ...anthropicMessages.requestHeaders, "anthropic-beta": structuredToolsBeta },
  };
}

const toolResults = z.array(z.json());

export function checkMessagesToolResultDeclaration(tool: ToolConfig) {
  assert.ok(tool.mockResults === undefined || toolResults.safeParse(tool.mockResults).success, "Messages mockResults must be an array of JSON values");
  assert.ok(tool.mockError === undefined || typeof tool.mockError === "string" && tool.mockError.trim(), "Messages mockError must be a nonempty string");
}

export function messagesExchangeCount(config: Config) {
  const count = config.stopWhenStepCount ?? 1;
  assert.ok(Number.isSafeInteger(count) && count >= 1 && count <= 4, "Messages requires one to four declared exchanges");
  if (count > 1) assert.ok(config.operation !== "generate" && Object.keys(config.tools ?? {}).length, "Messages multi-turn acquisition requires streaming client tools");
  return count;
}

function publicText(text: unknown) {
  assert.ok(typeof text === "string" && text.trim() && !/\$\{/.test(text) && Buffer.byteLength(text, "utf8") <= recordingMaxPromptBytes,
    "Messages acquisition requires bounded public text without environment placeholders");
  return text;
}

export function messagesRequestForRecording(config: Config) {
  for (const key of Object.keys(config)) assert.ok(recordingConfigKeys.has(key), `unsupported Messages recording config field: ${key}`);
  assert.ok(config.operation === undefined || config.operation === "stream" || config.operation === "generate", "invalid Messages operation");
  assert.ok(config.maxRetries === undefined || config.maxRetries === 0, "Messages acquisition does not retry");
  assert.ok(recordingModels.has(config.model), "Messages acquisition requires an approved model");
  assert.ok((config.prompt === undefined) !== (config.messages === undefined), "declare either a prompt or message history");
  const count = messagesExchangeCount(config);
  const profile = messagesScenarioProfile(config);
  const stream = config.operation !== "generate";
  const messages: Anthropic.MessageParam[] = config.messages?.map(message => {
    assert.ok((message.role === "user" || message.role === "assistant") && !message.providerOptions, "Messages history requires client user or assistant content");
    if (typeof message.content === "string") return { role: message.role, content: publicText(message.content) };
    assert.ok(Array.isArray(message.content) && message.content.length, "Messages history needs text blocks");
    return { role: message.role, content: message.content.map(block => {
      assert.deepEqual(Object.keys(block).sort(), ["text", "type"], "Messages history supports plain text blocks only");
      assert.equal(block.type, "text", "Messages history supports plain text blocks only");
      return { type: "text", text: publicText(block.text) };
    }) };
  }) ?? [{ role: "user", content: [{ type: "text", text: publicText(config.prompt) }] }];
  assert.ok(messages[0]?.role === "user" && messages.at(-1)?.role === "user", "Messages history must begin and end with a user turn");
  const tools = Object.entries(config.tools ?? {}).map(([name, tool]) => {
    assert.ok(/^[A-Za-z0-9_-]{1,64}$/.test(name) && !tool.providerOptions && !tool.needsApproval && !tool.modelOutput &&
      tool.inputSchema?.type === "object", "Messages client tool requires a declared object schema");
    assert.ok(tool.inputSchema.$async === undefined || tool.inputSchema.$async === false, "Messages tool schema must validate synchronously");
    assert.ok(tool.strict === undefined || typeof tool.strict === "boolean", "Messages strict flag must be boolean");
    checkMessagesToolResultDeclaration(tool);
    assert.ok(count === 1 || tool.mockError !== undefined || tool.mockResults?.length, "Messages continuation requires fixture-owned tool results");
    return { name, description: publicText(tool.description), input_schema: { ...tool.inputSchema, type: "object" as const },
      ...(stream ? { eager_input_streaming: true } : {}), ...(tool.strict === undefined ? {} : { strict: tool.strict }) };
  });
  assert.ok(tools.length <= 4, "Messages input may declare up to four client tools");
  const choice = config.toolChoice?.type ?? (count > 1 ? "required" : "auto");
  const name = config.toolChoice?.toolName;
  assert.ok(choice === "auto" || choice === "none" || choice === "required" || choice === "tool", "invalid Messages tool choice");
  if (choice === "tool") assert.ok(tools.some(tool => tool.name === name), "Messages tool choice names an undeclared tool");
  if (config.toolChoice) assert.ok(tools.length, "Messages tool choice requires declared tools");
  const request = {
    model: config.model, messages, max_tokens: profile.max_tokens ?? (tools.length ? 192 : messages.length > 1 || config.system ? 96 : recordingMaxTokens),
    ...(stream ? { stream: true } : {}),
    ...(profile.stop_sequences ? { stop_sequences: profile.stop_sequences } : {}),
    ...(config.system === undefined ? {} : { system: [{ type: "text", text: publicText(config.system) }] }),
    ...(tools.length ? { tools, tool_choice: choice === "tool" ? { type: "tool", name } : { type: choice === "required" ? "any" : choice } } : {}),
  };
  assert.ok(Buffer.byteLength(JSON.stringify(request), "utf8") <= 16_384, "Messages initial request exceeds the public payload limit");
  return request;
}

function project(message: Anthropic.Message) {
  const { model, id, role, stop_reason, stop_sequence, usage, content } = message;
  return {
    model, id, role, stopReason: stop_reason ?? "", stopSequence: stop_sequence ?? null,
    usage: [usage.input_tokens, usage.output_tokens, usage.cache_read_input_tokens ?? 0, usage.cache_creation_input_tokens ?? 0],
    content: content.map(block => {
      if (block.type === "text") return { type: block.type, ...(block.text && { text: block.text }) };
      if (block.type === "tool_use") return { type: block.type, id: block.id, name: block.name, input: block.input };
      return { type: block.type };
    }),
  };
}

function observe(event: Anthropic.RawMessageStreamEvent) {
  if (event.type === "content_block_start" && event.content_block.type === "tool_use") {
    const { id, name, input } = event.content_block;
    return { type: event.type, index: event.index, toolStart: { id, name, input: structuredClone(input) } };
  }
  if (event.type === "content_block_delta") {
    const { type, index, delta } = event;
    if (delta.type === "text_delta" && delta.text) return { type, index, delta: delta.text };
    if (delta.type === "input_json_delta") return { type, index, inputJSONDelta: delta.partial_json };
    return { type, index };
  }
  return "index" in event ? { type: event.type, index: event.index } : { type: event.type };
}

function messagesFailure(error: unknown, signal: AbortSignal, deadline: AbortSignal) {
  if (signal.aborted) return { kind: "canceled" as const };
  if (deadline.aborted || error instanceof APIConnectionTimeoutError) return { kind: "timeout" as const };
  if (error instanceof APIConnectionError) return { kind: "transport" as const };
  if (error instanceof APIError && typeof error.status === "number") return { kind: "http" as const, status: error.status };
  return { kind: "protocol" as const };
}

export async function captureMessages({ baseURL, token, request, full }: MessagesDriverInput, signal: AbortSignal, firstEvent?: () => void) {
  const loopbackError = "Messages SDK requires a loopback recording or replay endpoint";
  assert.ok(typeof baseURL === "string" && URL.canParse(baseURL) && !/[?#]/.test(baseURL), loopbackError);
  const endpoint = new URL(baseURL);
  assert.ok(endpoint.protocol === "http:" && endpoint.hostname === "127.0.0.1" && endpoint.port && !endpoint.username && !endpoint.password,
    loopbackError);
  assert.ok(typeof token === "string" && token.trim(), "Messages SDK requires a credential");
  assert.ok(!process.env.ANTHROPIC_CUSTOM_HEADERS, "Messages SDK does not accept ambient custom headers");
  const { model, max_tokens, messages, stream } = request;
  assert.ok(typeof model === "string" && model.trim() && Array.isArray(messages) && messages.length, "Messages SDK requires a model and messages");
  assert.ok(typeof max_tokens === "number" && Number.isSafeInteger(max_tokens) && max_tokens > 0, "Messages SDK requires positive max_tokens");
  assert.ok(stream === undefined || typeof stream === "boolean", "Messages SDK expects a boolean stream flag");
  const protocol = messagesProtocolForRequest(request);
  const expectedHeaders: Readonly<Record<string, string>> = protocol.requestHeaders;
  const path = endpoint.pathname.replace(/\/$/, "") + messagesPath;
  const deadline = AbortSignal.timeout(timeoutMs);
  const invocation = AbortSignal.any([signal, deadline]);
  const dispatcher = new Agent();
  const requests: { method: string; path: string; credential: string; status: number; model: string }[] = [];
  const events: ReturnType<typeof observe>[] = [];
  const sdkResult: SDKResult | undefined = full ? { events: [] } : undefined;
  const observation: { sdk?: SDKResult } = sdkResult ? { sdk: sdkResult } : {};
  try {
    invocation.throwIfAborted();
    const client = new Anthropic({
      baseURL: endpoint.href, authToken: token, webhookKey: null, maxRetries: 0, timeout: timeoutMs, logLevel: "off", openTelemetry: false,
      defaultHeaders: protocol.requestHeaders,
      fetch: async (target, init) => {
        const wire = new Request(target, { ...init, redirect: "error" });
        const targetURL = new URL(wire.url);
        assert.ok(targetURL.origin === endpoint.origin && targetURL.pathname === path && !targetURL.search && wire.method === "POST", loopbackError);
        assert.ok(wire.headers.get("authorization") === `Bearer ${token}` && !wire.headers.has("x-api-key"), "unexpected Messages SDK authorization");
        assert.equal(wire.headers.get("anthropic-version"), messagesAPIVersion, "unexpected Messages SDK API version");
        assert.equal(wire.headers.get("anthropic-beta"), expectedHeaders["anthropic-beta"] ?? null, "unexpected Messages SDK beta header");
        const body = await wire.clone().json() as { model: string };
        const options: RequestInit & { dispatcher: Agent } = { dispatcher };
        const response = await fetch(wire, options);
        requests.push({ method: wire.method, path: targetURL.pathname, credential: "bearer", status: response.status, model: body.model });
        return response;
      },
    });
    const params = { ...request, model, max_tokens, messages };
    if (!stream) {
      const message = await client.messages.create(params, { signal: invocation });
      invocation.throwIfAborted();
      if (sdkResult) sdkResult.result = message;
      return { completed: true, requests, message: project(message), events, ...observation };
    }
    const sdk = client.messages.stream({ ...params, stream: true }, { signal: invocation });
    if (sdkResult) sdk.on("streamEvent", event => sdkResult.events.push(structuredClone(event)));
    for await (const event of sdk) {
      firstEvent?.();
      firstEvent = undefined;
      events.push(observe(event));
    }
    const message = await sdk.finalMessage();
    if (sdkResult) sdkResult.result = message;
    invocation.throwIfAborted();
    const completed = events.at(-1)?.type === "message_stop" && events.filter(event => event.type === "message_stop").length === 1;
    return { completed, requests, message: project(message), events, ...observation };
  } catch (error) {
    return { completed: false, requests, message: undefined, events, error: messagesFailure(error, signal, deadline), ...observation };
  } finally {
    await dispatcher.destroy();
  }
}
