import assert from "node:assert/strict";
import { createRequire } from "node:module";
import Anthropic, { APIError, APIConnectionError, APIConnectionTimeoutError } from "@anthropic-ai/sdk";
import { Agent } from "undici";
import type { Config } from "./common.mts";
import { anthropicMessages } from "./official-profile.mts";

export interface MessagesDriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
}

const timeoutMs = 15_000;
const recordingMaxTokens = 32;
const recordingMaxPromptBytes = 1_024;
const recordingConfigKeys = new Set(["model", "prompt", "operation", "maxRetries"]);

export const messagesPath = anthropicMessages.path;
export const messagesAPIVersion = anthropicMessages.requestHeaders["anthropic-version"];
export const messagesRecordingModel = "claude-haiku-4-5-20251001";

export function verifyMessagesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("@anthropic-ai/sdk/version");
  assert.equal(VERSION, version, "installed official Anthropic SDK must match the manifest pin");
}

export function messagesRequestForRecording(config: Config) {
  for (const key of Object.keys(config)) assert.ok(recordingConfigKeys.has(key), `unsupported Messages recording config field: ${key}`);
  assert.ok(config.operation === undefined || config.operation === "stream", "initial Messages acquisition only supports streaming");
  assert.ok(config.maxRetries === undefined || config.maxRetries === 0, "Messages acquisition does not retry");
  assert.equal(config.model, messagesRecordingModel, "Messages acquisition requires the approved model");
  assert.ok(typeof config.prompt === "string" && config.prompt.trim() && !/\$\{/.test(config.prompt) &&
    Buffer.byteLength(config.prompt, "utf8") <= recordingMaxPromptBytes, "Messages acquisition requires a bounded public prompt without environment placeholders");
  return {
    model: config.model, messages: [{ role: "user", content: [{ type: "text", text: config.prompt }] }],
    max_tokens: recordingMaxTokens, stream: true,
  } satisfies Anthropic.MessageCreateParamsStreaming;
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
  if (event.type === "content_block_delta") {
    const { type, index, delta } = event;
    if (delta.type === "text_delta" && delta.text) return { type, index, delta: delta.text };
    if (delta.type === "input_json_delta" && delta.partial_json) return { type, index, delta: delta.partial_json };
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

export async function captureMessages({ baseURL, token, request }: MessagesDriverInput, signal: AbortSignal) {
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
  const path = endpoint.pathname.replace(/\/$/, "") + messagesPath;
  const deadline = AbortSignal.timeout(timeoutMs);
  const invocation = AbortSignal.any([signal, deadline]);
  const dispatcher = new Agent();
  const requests: { method: string; path: string; credential: string; status: number; model: string }[] = [];
  const events: ReturnType<typeof observe>[] = [];
  try {
    invocation.throwIfAborted();
    const client = new Anthropic({
      baseURL: endpoint.href, authToken: token, webhookKey: null, maxRetries: 0, timeout: timeoutMs, logLevel: "off", openTelemetry: false,
      defaultHeaders: { "anthropic-version": messagesAPIVersion },
      fetch: async (target, init) => {
        const wire = new Request(target, { ...init, redirect: "error" });
        const targetURL = new URL(wire.url);
        assert.ok(targetURL.origin === endpoint.origin && targetURL.pathname === path && !targetURL.search && wire.method === "POST", loopbackError);
        assert.ok(wire.headers.get("authorization") === `Bearer ${token}` && !wire.headers.has("x-api-key"), "unexpected Messages SDK authorization");
        assert.equal(wire.headers.get("anthropic-version"), messagesAPIVersion, "unexpected Messages SDK API version");
        assert.ok(!wire.headers.has("anthropic-beta"), "unexpected Messages SDK beta header");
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
      return { completed: true, requests, message: project(message), events };
    }
    const sdk = client.messages.stream({ ...params, stream: true }, { signal: invocation });
    for await (const event of sdk) events.push(observe(event));
    const message = await sdk.finalMessage();
    invocation.throwIfAborted();
    const completed = events.at(-1)?.type === "message_stop" && events.filter(event => event.type === "message_stop").length === 1;
    return { completed, requests, message: project(message), events };
  } catch (error) {
    return { completed: false, requests, events, error: messagesFailure(error, signal, deadline) };
  } finally {
    await dispatcher.destroy();
  }
}
