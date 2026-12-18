import { createServer, request as httpRequest, type IncomingHttpHeaders, type IncomingMessage, type RequestListener } from "node:http";
import { Agent, request as httpsRequest } from "node:https";
import { verify } from "node:crypto";
import { EventStreamCodec } from "@smithy/eventstream-codec";
import { check, checkLocalRequest, RecordingError, screenPublic, tokenLimit, transportFailure, type NativeBody, type RecordingCase } from "./inbound-record-case.mts";
import { checkSDKResult, requestPath } from "./inbound-record-sdk.mts";
import { checkBedrockRequest } from "./gateway-native-replay.mts";
import { replayHeaderAllowed } from "./replay-response.mts";

export const responseLimit = 2 * 1024 * 1024;
const utf8 = new TextDecoder("utf-8", { fatal: true });
const codec = new EventStreamCodec(bytes => utf8.decode(bytes), text => new TextEncoder().encode(text));
const agent = new Agent({ keepAlive: false, rejectUnauthorized: true, proxyEnv: {
  HTTPS_PROXY: process.env.HTTPS_PROXY, https_proxy: process.env.https_proxy, NO_PROXY: process.env.NO_PROXY, no_proxy: process.env.no_proxy,
} });
export const requestHeaders = new Set(["content-type", "anthropic-version", "anthropic-beta", "x-amz-content-sha256", "x-amz-target"]);

export function nativeHost(c: RecordingCase) {
  switch (c.backend.provider) {
    case "anthropic": return "api.anthropic.com";
    case "openai": return "api.openai.com";
    case "bedrock": return `bedrock-runtime.${c.backend.region}.amazonaws.com`;
    case "vertex": return `${c.backend.location === "global" ? "" : c.backend.location + "-"}aiplatform.googleapis.com`;
  }
}

function nativeAPI(c: RecordingCase) {
  return c.backend.provider === "openai" ? c.mode === "direct" ? c.api : "responses" : c.backend.provider === "bedrock" ? "bedrock" : "messages";
}

function allowedPath(c: RecordingCase, path: string, stream: boolean) {
  switch (c.backend.provider) {
    case "anthropic": return path === requestPath.messages || (c.mode === "gateway" && path === requestPath.messages + "?beta=true");
    case "openai": return path === requestPath[c.mode === "direct" ? c.api : "responses"];
    case "bedrock": {
      const part = path.match(/^\/model\/([^/?]+)\/converse(-stream)?$/);
      return part && decodeURIComponent(part[1]) === c.backend.model && Boolean(part[2]) === stream;
    }
    case "vertex": {
      const { project, location, model } = c.backend;
      const prefix = `/v1/projects/${project}/locations/${location}/publishers/anthropic/models/`;
      const suffix = stream ? ":streamRawPredict" : ":rawPredict";
      return path.startsWith(prefix) && path.endsWith(suffix) && decodeURIComponent(path.slice(prefix.length, -suffix.length)) === model;
    }
  }
}

export async function listenLocal(handler: RequestListener) {
  const listener = createServer(handler);
  await new Promise<void>((resolve, reject) => {
    listener.once("error", reject);
    listener.listen(0, "127.0.0.1", () => { listener.off("error", reject); resolve(); });
  });
  const address = listener.address();
  check(address && typeof address !== "string", "cannot start recording listener");
  return { origin: `http://127.0.0.1:${address.port}`, close: () => new Promise<void>((resolve, reject) => {
    listener.close(error => error ? reject(error) : resolve());
    listener.closeAllConnections();
  }) };
}

export async function withRecordingEndpoint<T>(close: () => Promise<void>, run: () => Promise<T>) {
  let failed = false;
  try { return await run(); }
  catch (error) { failed = true; throw error; }
  finally {
    try { await close(); }
    catch { if (!failed) throw new RecordingError("local recording transport did not close cleanly"); }
  }
}

export async function readBytes(message: IncomingMessage, limit: number) {
  const chunks: Buffer[] = [];
  let length = 0;
  for await (const chunk of message) {
    length += chunk.length;
    check(length <= limit, "recording exceeded the byte limit");
    chunks.push(chunk);
  }
  check(message.complete, "incomplete HTTP message");
  return Buffer.concat(chunks, length);
}

const diagnosticMedia = new Set([
  "application/json", "application/problem+json", "application/octet-stream", "application/vnd.amazon.eventstream", "text/event-stream", "text/html", "text/plain",
]);
const diagnosticEncodings = new Set(["identity", "gzip", "deflate", "br", "zstd", "compress", "x-gzip"]);
const diagnosticErrors = new Set([
  "invalid_request_error", "authentication_error", "permission_error", "not_found_error", "request_too_large", "rate_limit_error", "api_error", "overloaded_error", "server_error",
  "invalid_parameter", "unknown_parameter", "unsupported_parameter", "unsupported_value", "invalid_value", "invalid_type", "missing_required_parameter",
  "model_not_found", "model_not_supported", "model_not_available", "invalid_api_key", "insufficient_quota", "rate_limit_exceeded", "context_length_exceeded", "permission_denied",
]);

function safeFact(value: unknown, allowed: ReadonlySet<string>, secrets: Set<string>) {
  if (typeof value !== "string" || !allowed.has(value)) return undefined;
  try { screenPublic(value, secrets); return value; }
  catch { return undefined; }
}

async function responseMismatch(response: IncomingMessage, status: number, media: string | undefined, encoding: string,
  expectedStatus: number, expectedMedia: string, secrets: Set<string>) {
  const actualMedia = safeFact(media?.toLowerCase(), diagnosticMedia, secrets) ?? "unreported";
  const actualEncoding = safeFact(encoding.toLowerCase(), diagnosticEncodings, secrets) ?? "unreported";
  const facts: string[] = [];
  const deadline = setTimeout(() => response.destroy(), 2_000);
  try {
    if (encoding === "identity") {
      const json: unknown = JSON.parse(utf8.decode(await readBytes(response, 16 * 1024)));
      const error = (json as { error?: Record<string, unknown> } | null)?.error;
      for (const field of ["type", "code"]) {
        const value = safeFact(error?.[field], diagnosticErrors, secrets);
        if (value) facts.push(`error ${field} ${value}`);
      }
    }
  } catch { facts.length = 0; }
  finally { clearTimeout(deadline); response.destroy(); }
  const detail = facts.length ? `; ${facts.join(", ")}` : "";
  return new RecordingError(`native HTTP mismatch: status ${status} (expected ${expectedStatus}); media ${actualMedia} (expected ${expectedMedia}); encoding ${actualEncoding} (expected identity)${detail}`);
}

function endToEnd(headers: IncomingHttpHeaders) {
  const { connection, ...rest } = headers;
  for (const key of [...connection?.toLowerCase().split(/\s*,\s*/) ?? [], "keep-alive", "transfer-encoding", "upgrade", "te", "trailer",
    "proxy-authenticate", "proxy-authorization"]) delete rest[key];
  return rest;
}

export function selectHeaders(headers: IncomingHttpHeaders, allow: (key: string) => boolean) {
  return Object.fromEntries(Object.entries(headers).filter(([key, value]) => allow(key) && typeof value === "string")) as Record<string, string>;
}

export interface NativeExchange {
  request: { method: "POST"; path: string; headers: Record<string, string>; body: string };
  http: { status: number; headers: Record<string, string> };
  bytes: Buffer;
  framing: "json" | "sse" | "eventstream";
}

function parseResponseJSON(text: string, path: string, onInvalid?: () => void) {
  try { return JSON.parse(text); }
  catch {
    onInvalid?.();
    throw new RecordingError(`invalid native response JSON at ${path}`);
  }
}

export function screenExchange(c: RecordingCase, { bytes, framing, http, request }: NativeExchange, streamError: boolean, secrets: Set<string>) {
  screenPublic({ request }, secrets, "request");
  screenPublic({ http }, secrets, "response");
  const api = nativeAPI(c);
  if (framing !== "eventstream") {
    screenHTTPBody(api, framing, http.status, bytes, streamError, secrets, true);
    return;
  }
  let terminal: string | undefined;
  let index = 0;
  for (let offset = 0; offset < bytes.length;) {
    check(bytes.length - offset >= 16, "incomplete Bedrock frame");
    const length = bytes.readUInt32BE(offset);
    check(length >= 16 && length <= bytes.length - offset, "invalid Bedrock frame length");
    const frame = codec.decode(bytes.subarray(offset, offset += length));
    const path = `$.frames[${index++}]`;
    screenPublic(frame.headers, secrets, "response", `${path}.headers`);
    const body = parseResponseJSON(utf8.decode(frame.body), `${path}.body`, () => screenPublic(bytes.toString("latin1"), secrets, "response", "$.body"));
    screenPublic(body, secrets, "response", `${path}.body`);
    const name = frame.headers[":event-type"]?.value;
    const kind = frame.headers[":message-type"]?.value;
    if (name === "metadata" && terminal === "messageStop") continue;
    check(!terminal, "Bedrock stream continued after its terminal event");
    const exception = frame.headers[":exception-type"];
    if (kind === "exception" && exception?.type === "string" && exception.value.trim()) terminal = "error";
    else if (kind === "event" && name === "messageStop") terminal = name;
  }
  screenPublic(bytes.toString("latin1"), secrets, "response", "$.body");
  check(terminal === (streamError ? "error" : "messageStop"), "Bedrock stream lacks the declared terminal event");
}

export function screenHTTPBody(api: "chat" | "messages" | "responses" | "bedrock", framing: "json" | "sse" | "empty", status: number,
  bytes: Buffer, streamError: boolean, secrets: Set<string>, sdkResult: boolean) {
  if (framing === "empty") {
    check(bytes.length === 0, "unexpected body on bodyless response");
    return;
  }
  const text = utf8.decode(bytes);
  if (framing === "json") {
    screenPublic(text, secrets, "response", "$.body");
    const body = parseResponseJSON(text, "$.body");
    if (sdkResult && status === 200) checkSDKResult(api, body);
    return;
  }
  const blocks = text.replace(/\r\n?/g, "\n").split("\n\n");
  check(!blocks.pop()?.trim(), "incomplete native SSE event");
  const events = blocks.flatMap((block, index) => {
    const lines = block.split("\n");
    const data = lines.filter(line => /^data(?::|$)/.test(line)).map(line => line.slice(5).replace(/^ /, "")).join("\n");
    if (!data) return [];
    if (data === "[DONE]") return [data];
    const path = `$.events[${index}]`;
    const value = parseResponseJSON(data, path, () => screenPublic(text, secrets, "response", "$.body"));
    screenPublic(value, secrets, "response", path);
    return [lines.some(line => /^event: ?error$/.test(line)) || ((api === "chat" || api === "responses") && value.error) || value.type === "response.failed" ? "error" : value.type];
  });
  screenPublic(text, secrets, "response", "$.body");
  const terminal = streamError && api === "chat" && events.at(-1) === "[DONE]" ? events.at(-2) : events.at(-1);
  const successes = api === "chat" ? ["[DONE]"] : api === "messages" ? ["message_stop"] : ["response.completed", "response.incomplete"];
  check(streamError ? terminal === "error" : successes.includes(terminal) && !events.includes("error"), "native SSE lacks the declared terminal event");
}

export function startTap(c: RecordingCase, target: URL, token: string, credentials: { key: string; env: Record<string, string> },
  secrets: Set<string>, signal: AbortSignal) {
  let active: { request: NativeBody; status: number; streamError: boolean; used?: boolean; oauth?: boolean; exchange?: NativeExchange } | undefined;
  let oauthToken: string | undefined;
  let error: unknown;
  const serve = (fn: (req: IncomingMessage) => Promise<{ bytes: Buffer; headers: IncomingHttpHeaders; status: number }>): RequestListener =>
    (req, res) => { void fn(req).then(({ bytes, headers, status }) => res.writeHead(status, headers).end(bytes))
      .catch(err => { error = err; res.destroy(); }); };
  const handler = serve(async req => {
    const turn = active;
    check(!error && turn && !turn.used, "unexpected native request");
    turn.used = true;
    const path = req.url ?? "";
    check(req.method === "POST" && allowedPath(c, path, turn.request.stream === true), "unexpected native request target");
    const bytes = await readBytes(req, c.limits.maxRequestBytes);
    const body = utf8.decode(bytes);
    const json: NativeBody = JSON.parse(body);
    const api = nativeAPI(c);
    checkLocalRequest(json, api);
    const provider = c.backend.provider;
    const { key, env } = credentials;
    const headers = endToEnd(req.headers);
    if (c.mode === "direct" && provider !== "vertex") {
      check(headers.authorization === `Bearer ${token}` && headers["x-api-key"] === undefined, "invalid local SDK credential");
      if (api === "messages") {
        delete headers.authorization;
        headers["x-api-key"] = key;
      } else headers.authorization = `Bearer ${key}`;
    } else {
      if (c.mode === "gateway") check(headers.host === nativeHost(c), "Gateway did not use the approved native host");
      if (c.backend.provider === "bedrock") {
        checkBedrockRequest(req, bytes, { AWS_ACCESS_KEY_ID: env.AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY: env.AWS_SECRET_ACCESS_KEY,
          AWS_SESSION_TOKEN: env.AWS_SESSION_TOKEN }, c.backend.region);
        secrets.add(headers.authorization!.split("Signature=")[1]);
      } else {
        check(provider === "anthropic" ? headers["x-api-key"] === key && headers.authorization === undefined
          : (provider !== "vertex" || oauthToken) && headers.authorization === `Bearer ${provider === "vertex" ? oauthToken : key}` && headers["x-api-key"] === undefined,
        "request did not use the approved backend credential");
      }
    }
    const tokens = api === "bedrock" ? (json.inferenceConfig as NativeBody | undefined)?.maxTokens : tokenLimit(api, json);
    check(typeof tokens === "number" && Number.isSafeInteger(tokens) && tokens > 0 && tokens <= c.limits.maxOutputTokens,
      "native request exceeds the approved token budget");
    if (provider === "anthropic" || provider === "openai") check(json.model === c.backend.model, "native request model differs from approval");
    check(provider !== "openai" || json.store === false, "native OpenAI request would permit storage");
    if (!String(headers.authorization).match(/SignedHeaders=[^,]*\baccept-encoding\b/)) delete headers["accept-encoding"];
    headers.host = nativeHost(c);
    headers["content-length"] = String(bytes.length);
    const request = { method: "POST" as const, path, body, headers: selectHeaders(headers, name => requestHeaders.has(name)) };
    screenPublic(request, secrets, "request");
    const upstream = await send(target, path, headers, bytes, signal);
    const status = upstream.statusCode ?? 0;
    const http = { status, headers: selectHeaders(upstream.headers, replayHeaderAllowed) };
    const framing = turn.status >= 400 || turn.request.stream !== true ? "json" : provider === "bedrock" ? "eventstream" : "sse";
    const expectedMedia = framing === "sse" ? "text/event-stream" : framing === "eventstream" ? "application/vnd.amazon.eventstream" : "application/json";
    const media = http.headers["content-type"]?.split(";", 1)[0]?.trim();
    const encoding = upstream.headers["content-encoding"] ?? "identity";
    if (status !== turn.status || media !== expectedMedia || encoding !== "identity") {
      throw await responseMismatch(upstream, status, media, encoding, turn.status, expectedMedia, secrets);
    }
    const exchange = { bytes: await readBytes(upstream, responseLimit), framing, http, request } as const;
    screenExchange(c, exchange, turn.streamError, secrets);
    turn.exchange = exchange;
    return { bytes: exchange.bytes, headers: endToEnd(upstream.headers), status };
  });
  const oauth = (target: URL) => serve(async req => {
    const turn = active;
    check(!error && turn && !turn.used && !turn.oauth && c.backend.provider === "vertex" && req.method === "POST" && req.url === "/token" &&
      req.headers["content-type"] === "application/x-www-form-urlencoded", "unexpected Vertex OAuth request");
    turn.oauth = true;
    const request = await readBytes(req, 16 * 1024);
    const form = new URLSearchParams(utf8.decode(request));
    const [header, payload, signature, ...rest] = (form.get("assertion") ?? "").split(".");
    const { private_key, client_email } = JSON.parse(credentials.env.VERTEX_SERVICE_ACCOUNT_KEY);
    check(form.size === 2 && form.get("grant_type") === "urn:ietf:params:oauth:grant-type:jwt-bearer" && signature && rest.length === 0 &&
      verify("sha256", Buffer.from(`${header}.${payload}`), private_key, Buffer.from(signature, "base64url")), "unapproved Vertex OAuth assertion");
    const claims = JSON.parse(Buffer.from(payload, "base64url").toString("utf8"));
    check(claims.iss === client_email && claims.aud === "https://oauth2.googleapis.com/token" &&
      claims.scope === "https://www.googleapis.com/auth/cloud-platform", "unapproved Vertex OAuth claims");
    const response = await send(target, "/token", { "content-type": req.headers["content-type"], "content-length": String(request.length) }, request, signal);
    const bytes = await readBytes(response, 16 * 1024);
    const { access_token } = JSON.parse(utf8.decode(bytes));
    check(response.statusCode === 200 && typeof access_token === "string" && access_token, "Vertex OAuth did not return a token");
    oauthToken = access_token;
    secrets.add(access_token);
    return { bytes, headers: { "content-type": "application/json" }, status: 200 };
  });
  return {
    handler, oauth,
    begin(request: NativeBody, status: number, streamError: boolean) { active = { request, status, streamError }; },
    finish(sdkFailure?: RecordingError, sdkStatus?: number) {
      if (error) throw transportFailure("native HTTP", error);
      if (sdkFailure) throw sdkFailure;
      const exchange = active?.exchange;
      check(exchange, `no complete native exchange reached the recorder${sdkStatus === undefined ? "" : ` (SDK HTTP ${sdkStatus})`}`);
      active = undefined;
      return exchange;
    },
  };
}

export type HTTPMethod = "GET" | "HEAD" | "POST";

export function send(target: URL, path: string, headers: IncomingHttpHeaders, bytes: Buffer, signal: AbortSignal, method: HTTPMethod = "POST") {
  return new Promise<IncomingMessage>((resolve, reject) => {
    const tls = target.protocol === "https:";
    const request = (tls ? httpsRequest : httpRequest)(target, { path, method, headers, signal, agent: tls ? agent : false }, resolve);
    request.once("error", reject);
    request.end(bytes);
  });
}
