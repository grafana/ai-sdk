import { Agent as HTTPAgent } from "node:http";
import { createRequire } from "node:module";
import Anthropic from "@anthropic-ai/sdk";
import type { BetaMessage, MessageCreateParamsNonStreaming } from "@anthropic-ai/sdk/resources/beta/messages/messages";
import AnthropicVertex from "@anthropic-ai/vertex-sdk";
import { JWT } from "google-auth-library";
import OpenAI from "openai";
import type { ChatCompletion, ChatCompletionCreateParamsNonStreaming } from "openai/resources/chat/completions";
import type { Response, ResponseCreateParamsNonStreaming } from "openai/resources/responses/responses";
import { Agent, fetch as localFetch } from "undici";
import { check, transportFailure, type API, type Followup, type NativeBody, type RecordingCase } from "./inbound-record-case.mts";
import { officialClientPin } from "./official-profile.mts";

export const clientSDK = (api: API, directVertex = false) => {
  const name = directVertex ? "@anthropic-ai/vertex-sdk" : api === "messages" ? "@anthropic-ai/sdk" : "openai";
  const version = officialClientPin(name);
  check(createRequire(import.meta.url)(`${name}/version`).VERSION === version, "installed official SDK differs from the recorded pin");
  return { name, version };
};

export const requestPath: Record<API, string> = { chat: "/v1/chat/completions", messages: "/v1/messages", responses: "/v1/responses" };

type VertexBackend = Extract<RecordingCase["backend"], { provider: "vertex" }>;

export const vertexOAuthHost = "oauth2.googleapis.com";

export function vertexRecordingClient(backend: VertexBackend, document: string, origin: string, signal: AbortSignal) {
  const { client_email, private_key, private_key_id } = JSON.parse(document);
  const authClient = new JWT({
    email: client_email, key: private_key, keyId: typeof private_key_id === "string" ? private_key_id : undefined, projectId: backend.project,
    scopes: "https://www.googleapis.com/auth/cloud-platform", useAuthRequestParameters: false,
    transporterOptions: {
      agent: new HTTPAgent({ keepAlive: false }), retry: false,
      adapter: (options, send) => {
        check(options.url.href === `https://${vertexOAuthHost}/token` && options.method === "POST", "unexpected Vertex SDK OAuth target");
        const headers = new Headers(options.headers);
        headers.set("content-type", "application/x-www-form-urlencoded");
        return send({ ...options, headers, url: new URL("/token", origin), redirect: "error", signal });
      },
    },
  });
  return { projectId: backend.project, region: backend.location, authClient };
}

type Result = ChatCompletion | BetaMessage | Response;

export function checkSDKResult(api: API | "bedrock", value: unknown) {
  check(value && typeof value === "object", "missing native or SDK result");
  const result = value as NativeBody;
  const output = result.output as NativeBody | undefined;
  const valid = api === "bedrock" ? typeof result.stopReason === "string" && Array.isArray((output?.message as NativeBody | undefined)?.content)
    : typeof result.id === "string" && result.id.length > 0 && (api === "messages" ? result.type === "message" && result.role === "assistant" &&
        Array.isArray(result.content) && typeof result.stop_reason === "string"
      : api === "responses" ? result.object === "response" && Array.isArray(output) && ["completed", "incomplete", "failed"].includes(String(result.status))
      : result.object === "chat.completion" && Array.isArray(result.choices) && result.choices.length > 0 && result.choices.every(choice => {
        const { message, finish_reason } = (choice ?? {}) as NativeBody;
        return (message as NativeBody | undefined)?.role === "assistant" && typeof finish_reason === "string";
      }));
  check(valid, "incomplete native or SDK result");
}

export interface Observation {
  request: { path: string; headers: Record<string, string>; body: string };
  status: number;
  events: unknown[];
  result?: Result;
  error?: { name: string; status?: number; body: unknown };
}

export async function observeSDK(api: API, origin: string, prefix: string, token: string, request: NativeBody, signal: AbortSignal,
  witness?: {
    firstEvent?: () => void;
    responseHeaders?: (headers: Headers) => void;
    errorEnvelope?: (body: unknown) => void;
    vertex?: ReturnType<typeof vertexRecordingClient>;
  }): Promise<Observation> {
  const vertex = witness?.vertex;
  const dispatcher = new Agent();
  const expected = origin + prefix + requestPath[api];
  const vertexPath = vertex && `/v1/projects/${vertex.projectId}/locations/${vertex.region}/publishers/anthropic/models/${request.model}:${request.stream === true ? "streamRawPredict" : "rawPredict"}`;
  const options = { signal, maxRetries: 0 };
  const events: unknown[] = [];
  const observeEvent = (event: unknown) => {
    if (!events.length) witness?.firstEvent?.();
    events.push(event);
  };
  let sent: Observation["request"] | undefined;
  let status: number | undefined;
  let result: Result | undefined;
  let failure: Observation["error"];
  const fetch: typeof globalThis.fetch = async (input, init) => {
    const url = new URL(input.toString());
    const approved = vertexPath ? url.origin === origin && !url.search && !url.hash && decodeURIComponent(url.pathname) === vertexPath : url.href === expected;
    check(!sent && approved && init?.method === "POST" && typeof init.body === "string", "SDK sent an unexpected request");
    const wireHeaders = new Headers(init.headers);
    const headers = Object.fromEntries([...wireHeaders].filter(([key]) => ["content-type", "anthropic-version", "anthropic-beta"].includes(key)));
    sent = { path: vertex ? url.pathname : requestPath[api], headers, body: init.body };
    const response = await localFetch(url, { ...init as Parameters<typeof localFetch>[1], dispatcher, redirect: "error" });
    status = response.status;
    witness?.responseHeaders?.(new Headers([...response.headers]));
    if (status >= 400 && witness?.errorEnvelope) witness.errorEnvelope(await response.clone().json());
    return response as unknown as globalThis.Response;
  };
  try {
    if (api === "messages") {
      const sdk = vertex ? new AnthropicVertex({ ...vertex, baseURL: origin + "/v1", webhookKey: null, fetch,
        logLevel: "off", openTelemetry: false, defaultHeaders: { "anthropic-version": "vertex-2023-10-16" } })
        : new Anthropic({ baseURL: origin + prefix, apiKey: null, authToken: token, webhookKey: null, fetch,
          logLevel: "off", openTelemetry: false });
      const params = request as unknown as MessageCreateParamsNonStreaming;
      if (request.stream === true) {
        const stream = sdk.beta.messages.stream({ ...params, stream: true }, options);
        for await (const event of stream) observeEvent(event);
        result = await stream.finalMessage();
      } else result = await sdk.beta.messages.create(params, options);
    } else {
      const sdk = new OpenAI({ baseURL: origin + prefix + "/v1", apiKey: token, adminAPIKey: null, organization: null, project: null,
        webhookSecret: null, fetch, logLevel: "off" });
      if (api === "chat") {
        const params = request as unknown as ChatCompletionCreateParamsNonStreaming;
        if (request.stream === true) {
          const stream = sdk.chat.completions.stream({ ...params, stream: true }, options);
          for await (const event of stream) observeEvent(event);
          result = await stream.finalChatCompletion();
        } else result = await sdk.chat.completions.create(params, options);
      } else {
        const params = request as unknown as ResponseCreateParamsNonStreaming;
        if (request.stream === true) {
          const stream = sdk.responses.stream({ ...params, stream: true }, options);
          for await (const event of stream) observeEvent(event);
          result = await stream.finalResponse();
        } else result = await sdk.responses.create(params, options);
      }
    }
  } catch (error) {
    if (error instanceof Anthropic.APIConnectionTimeoutError || error instanceof OpenAI.APIConnectionTimeoutError) {
      throw transportFailure("official SDK", error, "APIConnectionTimeoutError");
    }
    if (error instanceof Anthropic.APIConnectionError || error instanceof OpenAI.APIConnectionError) {
      throw transportFailure("official SDK", error, "APIConnectionError");
    }
    if (status !== undefined && (error instanceof Anthropic.APIError || error instanceof OpenAI.APIError)) {
      failure = { name: error.name, status: error.status, body: error.error };
    } else throw error;
  } finally {
    await dispatcher.destroy();
  }
  check(sent && status !== undefined, "SDK did not observe an HTTP response");
  return { request: sent, status, events, ...(result ? { result } : {}), ...(failure ? { error: failure } : {}) };
}

function json<T>(value: T): NativeBody[string] {
  return JSON.parse(JSON.stringify(value));
}

export function continueRequest(previous: NativeBody, result: Result | undefined, turn: Followup): NativeBody {
  check(result, "cannot continue without a completed SDK result");
  const request = { ...previous, ...turn.options };
  const results = [...turn.toolResults ?? []];
  const toolOutput = (name: string) => {
    const next = results.shift();
    check(next?.name === name, "declared tool results do not match the SDK calls in order");
    return typeof next.output === "string" ? next.output : JSON.stringify(next.output);
  };
  const input = turn.input;
  if ("choices" in result) {
    const message = result.choices[0]?.message;
    check(message?.role === "assistant" && !message.audio && !message.function_call && Array.isArray(previous.messages), "invalid or unsupported Chat continuation");
    const calls = message.tool_calls?.map(call => {
      check(call.type === "function", "unsupported Chat tool call");
      const { id, type, function: { name, arguments: args } } = call;
      return { id, type, function: { name, arguments: args } };
    });
    check(turn.chatAssistantHistory !== "agent" || !message.refusal, "agent-shaped Chat history cannot omit a refusal");
    const assistant = { role: message.role, content: message.content, tool_calls: calls,
      ...(turn.chatAssistantHistory === "agent" ? {} : { refusal: message.refusal }) };
    request.messages = [...previous.messages, json(assistant),
      ...(calls ?? []).map(call => ({ role: "tool", tool_call_id: call.id, content: toolOutput(call.function.name) })),
      ...(input === undefined ? [] : [{ role: "user", content: input }])];
  } else if ("content" in result) {
    check(result.role === "assistant" && Array.isArray(previous.messages), "invalid Messages continuation");
    const blocks = result.content.flatMap(block => block.type === "tool_use" ? [
      { type: "tool_result", tool_use_id: block.id, content: toolOutput(block.name) },
    ] : []);
    request.messages = [...previous.messages, json({ role: "assistant", content: result.content }),
      { role: "user", content: [...blocks, ...(typeof input === "string" ? [{ type: "text", text: input }] : input ?? [])] }];
  } else {
    check(result.status === "completed" && Array.isArray(result.output), "Responses continuation requires a completed result");
    const history = typeof previous.input === "string" ? [{ role: "user", content: previous.input }] : previous.input;
    check(Array.isArray(history), "invalid Responses input history");
    const output = result.output.filter(item => item.type !== "reasoning" || item.encrypted_content).map(item => {
      const native = json(item) as NativeBody;
      delete native.parsed_arguments;
      if (item.type === "message") {
        native.content = item.content.map(content => {
          const part = json(content) as NativeBody;
          delete part.parsed;
          return part;
        });
      }
      return native;
    });
    request.input = [...history, ...output, ...result.output.flatMap(item => item.type === "function_call" ? [
      { type: "function_call_output", call_id: item.call_id, output: toolOutput(item.name) },
    ] : []), ...(input === undefined ? [] : [{ role: "user", content: input }])];
  }
  check(results.length === 0, "declared tool result did not match an SDK call");
  return request;
}
