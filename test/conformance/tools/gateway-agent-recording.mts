import { agents, maxOutputTokens, maxRequestBytes, maxRequests, openRouterHost, recordObject, type AgentRun } from "./gateway-agent-profiles.mts";
import { check, checkExternalInputs, screenPublic, tokenLimit, transportFailure, type NativeBody } from "./inbound-record-case.mts";
import { readBytes, requestHeaders, responseLimit, screenHTTPBody, selectHeaders, send, type HTTPMethod } from "./inbound-record-transport.mts";
import { replayHeaderAllowed } from "./replay-response.mts";

const utf8 = new TextDecoder("utf-8", { fatal: true });
const clientHeaders = new Set([...requestHeaders, "x-app", "user-agent", "x-claude-code-request-class", "x-claude-code-compaction"]);
const modelsPath = /^\/v1\/models(?:\?limit=(?:1000|[1-9]\d{0,2}))?$/;

export interface AgentExchange {
  request: { method: HTTPMethod; path: string; headers: Record<string, string>; body: string };
  http: { status: number; headers: Record<string, string> };
  framing: "json" | "sse" | "empty";
  outputTokenCap?: number | null;
  bytes: Buffer;
}

export function agentRoute(api: string, method: unknown, path: unknown) {
  if (typeof path !== "string") return false;
  if (api === "messages") return method === "HEAD" && path === "/api/hello" || method === "GET" && modelsPath.test(path) ||
    method === "POST" && ["/v1/messages", "/v1/messages?beta=true", "/v1/messages/count_tokens", "/v1/messages/count_tokens?beta=true"].includes(path);
  return (api === "responses" || api === "chat") && method === "POST" && path === (api === "responses" ? "/v1/responses" : "/v1/chat/completions");
}

function allowedTool(tool: unknown, api: string): boolean {
  if (!recordObject(tool)) return false;
  if (api === "messages") return (tool.type === undefined || tool.type === "custom") && typeof tool.name === "string";
  return tool.type === "function" || api === "responses" && (tool.type === "custom" ||
    tool.type === "namespace" && Array.isArray(tool.tools) && tool.tools.every(t => recordObject(t) && ["function", "custom"].includes(String(t.type))) ||
    tool.type === "web_search" && tool.external_web_access === false);
}

export function createAgentRecorder(input: AgentRun, key: string, signal: AbortSignal, target?: URL) {
  const { api } = agents[input.agent];
  check(!input.openRouter || api === "chat", "OpenRouter capture requires a Chat agent");
  const host = input.openRouter ? openRouterHost : agents[input.agent].host;
  const origin = target ?? new URL(`https://${host}`);
  const secrets = new Set([input.dummy, key]);
  const pending = new Map<number, AgentExchange | undefined>();
  return {
    async forward(frame: Record<string, unknown>) {
      try {
        const { id, method, path, headers, body } = frame;
        check(typeof id === "number" && Number.isInteger(id) && id >= 1 && id <= maxRequests && !pending.has(id), "unapproved agent request count");
        check(agentRoute(api, method, path), "agent requested a method or path outside the approved profile");
        pending.set(id, undefined);
        check(recordObject(headers), "invalid agent request headers");
        const bearer = headers.authorization === `Bearer ${input.dummy}` && headers["x-api-key"] === undefined;
        const apiKey = api === "messages" && headers["x-api-key"] === input.dummy && headers.authorization === undefined;
        const anonymous = (method === "HEAD" || method === "GET") && headers.authorization === undefined && headers["x-api-key"] === undefined;
        check(bearer || apiKey || anonymous, "agent did not use the disposable credential");
        check(typeof body === "string" && body.length <= 4 * Math.ceil(maxRequestBytes / 3), "agent request is too large");
        const bytes = Buffer.from(body, "base64");
        check(bytes.length <= maxRequestBytes && bytes.toString("base64") === body, "invalid agent request bytes");
        const request = { method: method as HTTPMethod, path: path as string, headers: selectHeaders(headers as Record<string, string>, k => clientHeaders.has(k)), body: utf8.decode(bytes) };
        screenPublic(request, secrets);
        let outputTokenCap: number | null | undefined;
        if (method === "POST") {
          const json: unknown = JSON.parse(request.body);
          check(recordObject(json) && typeof json.model === "string" && [input.model, input.small].filter(Boolean).includes(json.model), "agent model differs from approval");
          check(json.store === false || api !== "responses" && json.store === undefined, "agent request would permit storage");
          check(json.previous_response_id === undefined && json.conversation === undefined && json.background !== true, "agent request would reference or store remote state");
          check(json.n === undefined || json.n === 1, "agent requested multiple completions");
          check(!input.openRouter || !["provider", "data_collection", "zdr", "transforms", "route", "models", "plugins"].some(field => Object.hasOwn(json, field)),
            "OpenRouter capture cannot override provider routing policy");
          check(json.tools === undefined || Array.isArray(json.tools), "invalid agent tool definitions");
          if (Array.isArray(json.tools)) for (const tool of json.tools) {
            const kind = recordObject(tool) ? ["web_search", "local_shell", "shell", "image_generation", "tool_search", "namespace"].find(type => type === tool.type) : undefined;
            check(allowedTool(tool, api), `agent used an unapproved tool declaration${kind ? ` (${kind})` : ""}`);
          }
          checkExternalInputs(json);
          const tokens = tokenLimit(api, json as NativeBody);
          if (!request.path.includes("/count_tokens")) {
            const providerDefault = !["max_tokens", "max_completion_tokens", "max_output_tokens"].some(field => Object.hasOwn(json, field));
            check(providerDefault || Number.isInteger(tokens) && tokens > 0 && tokens <= maxOutputTokens, "agent request has no approved output token limit");
            outputTokenCap = providerDefault ? null : tokens;
          }
        } else check(bytes.length === 0, "agent sent a body on a bodyless request");
        const auth = anonymous && method === "HEAD" ? {} : api === "messages" ? { "x-api-key": key } : { authorization: `Bearer ${key}` };
        const nativePath = input.openRouter ? "/api" + request.path : request.path;
        const native = await send(origin, nativePath, { ...request.headers, ...auth, host, ...(method === "POST" ? { "content-length": String(bytes.length) } : {}) }, bytes, signal, request.method);
        const status = native.statusCode ?? 0;
        const http = { status, headers: selectHeaders(native.headers, replayHeaderAllowed) };
        const content = http.headers["content-type"]?.split(";", 1)[0]?.trim();
        check(status >= 200 && status <= 599 && !(status >= 300 && status < 400) && (native.headers["content-encoding"] ?? "identity") === "identity",
          "native response used an unapproved status or encoding");
        const framing = method === "HEAD" || status === 204 ? "empty" : content === "text/event-stream" ? "sse" : "json";
        check(framing !== "json" || content === "application/json", "native response used an unapproved media type");
        const received = await readBytes(native, responseLimit);
        screenPublic(http, secrets);
        screenHTTPBody(api, framing, status, received, false, secrets, false);
        const exchange = { request, http, framing, outputTokenCap, bytes: received } as const;
        pending.set(id, exchange);
        return { id, ...http, body: received.toString("base64") };
      } catch (error) { throw transportFailure("native HTTP", error); }
    },
    finish() {
      check(pending.size > 0 && [...pending.values()].every(Boolean), "agent did not produce complete admitted HTTP exchanges");
      return [...pending].sort(([a], [b]) => a - b).map(([, item]) => item!);
    },
  };
}
