import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request, type IncomingMessage, type ServerResponse } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pipeline } from "node:stream/promises";
import { isDeepStrictEqual } from "node:util";

export const chatReadFile = "note.txt";
export const chatReadPrompt = "Use the read tool to read note.txt, then finish.";
export const chatReadDone = "Read complete.";
const requestLimit = 128 * 1024;
const requestTimeout = 12_000;
const chatPath = "/chat/completions";
const nativePath = `/v1${chatPath}`;
const catalogPath = /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/modelcatalogs\/[a-z0-9-]+\/v1$/;

export type ReadTool = { name: string; arguments: Record<string, string> };
export type ChatReadMarkerControl = { marker: string; content: string };
type ReadTurn = { marker: string; callID: string; tool: ReadTool; wrongMarker?: ChatReadMarkerControl };
type JsonObject = Record<string, unknown>;
type Issue = "route" | "credential" | "request-body" | "unexpected-turn" | "model-or-stream" | "task-history" |
  "tool-advertisement" | "assistant-call" | "call-id-mismatch" | "marker-mismatch" | "controlled-marker-mismatch" | "mounted-transport";
interface Evidence {
  requestCount: number;
  statuses: number[];
  issues: Issue[];
}

export function chatReadCatalogURL(value: string) {
  const url = new URL(value);
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || !url.port ||
      !catalogPath.test(url.pathname) || url.href !== url.origin + url.pathname || value !== url.href) {
    throw new Error("expected an exact loopback catalog Chat base URL");
  }
  return url;
}

export function createChatReadWorkspace(parent = tmpdir()) {
  const root = mkdtempSync(join(parent, "gateway-agent-read-"));
  const close = () => rmSync(root, { recursive: true, force: true });
  try {
    const cwd = join(root, "workspace");
    const file = join(cwd, chatReadFile);
    const marker = `gateway_marker_${randomUUID().replaceAll("-", "")}`;
    mkdirSync(cwd, { mode: 0o700 });
    writeFileSync(file, marker + "\n", { flag: "wx", mode: 0o400 });
    return { root, cwd, file, marker, close };
  } catch (error) {
    close();
    throw error;
  }
}

function object(value: unknown): JsonObject | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? value as JsonObject : undefined;
}

function textContent(content: unknown): string | undefined {
  if (typeof content === "string") return content;
  if (!Array.isArray(content) || !content.every(part => object(part)?.type === "text" && typeof part.text === "string")) return;
  return content.map(part => part.text).join("");
}

function messages(body: JsonObject) {
  if (!Array.isArray(body.messages) || !body.messages.every(message => object(message))) return [];
  const history = body.messages as JsonObject[];
  const start = history.findIndex(message => message.role !== "system" && message.role !== "developer");
  return start === -1 ? [] : history.slice(start);
}

function matchesPrompt(message: JsonObject | undefined) {
  return message?.role === "user" && textContent(message.content) === chatReadPrompt && !message.tool_calls;
}

function toolAdvertised(body: JsonObject, tool: ReadTool) {
  if (!Array.isArray(body.tools)) return false;
  const advertised = body.tools.filter(candidate => {
    const definition = object(candidate);
    return definition?.type === "function" && object(definition.function)?.name === tool.name;
  });
  if (advertised.length !== 1) return false;
  const parameters = object(advertised[0].function.parameters);
  const properties = object(parameters?.properties);
  return parameters?.type === "object" && Object.keys(tool.arguments).every(name => object(properties?.[name])?.type === "string");
}

export function verifyChatReadContinuation(body: JsonObject, { marker, callID, tool, wrongMarker }: ReadTurn): Issue | undefined {
  const [user, assistant, result, ...extra] = messages(body);
  if (!matchesPrompt(user) || assistant?.role !== "assistant" || result?.role !== "tool" || extra.length) return "task-history";
  const calls = assistant.tool_calls;
  if (!Array.isArray(calls) || calls.length !== 1) return "assistant-call";
  const call = object(calls[0]);
  if (call?.id !== callID || result.tool_call_id !== callID) return "call-id-mismatch";
  const fn = object(call.function);
  if (call.type !== "function" || fn?.name !== tool.name || typeof fn.arguments !== "string") return "assistant-call";
  try {
    if (!isDeepStrictEqual(JSON.parse(fn.arguments), tool.arguments)) return "assistant-call";
  } catch { return "assistant-call"; }
  const all = body.messages as JsonObject[];
  if (wrongMarker) {
    const { content, ...metadata } = result;
    const outside = JSON.stringify({ ...body, messages: all.map(message => message === result ? metadata : message) });
    if (outside.includes(marker) || outside.includes(wrongMarker.marker)) return "task-history";
    return content === wrongMarker.content ? "controlled-marker-mismatch" : "marker-mismatch";
  }
  if (JSON.stringify(all.filter(message => message !== result)).includes(marker)) return "task-history";
  if (!textContent(result.content)?.match(/[a-zA-Z0-9_-]+/g)?.includes(marker)) return "marker-mismatch";
}

function initialIssue(body: JsonObject, marker: string, tool: ReadTool, wrongMarker?: string): Issue | undefined {
  const initial = messages(body);
  const encoded = JSON.stringify(body);
  if (initial.length !== 1 || !matchesPrompt(initial[0]) || encoded.includes(marker) ||
      (wrongMarker !== undefined && encoded.includes(wrongMarker))) return "task-history";
  if (!toolAdvertised(body, tool)) return "tool-advertisement";
}

function reject(response: ServerResponse, status: number, issue: Issue) {
  response.writeHead(status, { "content-type": "application/json" });
  response.end(JSON.stringify({ error: { type: "invalid_request_error", code: issue, message: issue } }));
}

async function readBody(req: IncomingMessage) {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    size += chunk.length;
    if (size > requestLimit) throw new Error("request too large");
    chunks.push(chunk);
  }
  return Buffer.concat(chunks);
}

async function serveLoopback(handle: (req: IncomingMessage, res: ServerResponse) => void | Promise<void>) {
  const pending = new Set<Promise<void>>();
  let handlerFailed = false;
  const server = createServer({ headersTimeout: requestTimeout, requestTimeout }, (req, res) => {
    const task = Promise.resolve().then(() => handle(req, res)).catch(() => {
      handlerFailed = true;
      res.destroy();
    });
    pending.add(task);
    void task.then(() => pending.delete(task));
  });
  server.setTimeout(requestTimeout, socket => socket.destroy());
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("missing loopback address");
  return {
    origin: `http://127.0.0.1:${address.port}`,
    async close() {
      await new Promise<void>((resolve, reject) => {
        server.close(error => error ? reject(error) : resolve());
        server.closeAllConnections();
      });
      await Promise.all(pending);
      if (handlerFailed) throw new Error("loopback request handler failed");
    },
  };
}

function stream(response: ServerResponse, model: string, turn: number, tool: ReadTool, callID: string) {
  const usage = { prompt_tokens: 5, completion_tokens: 2, total_tokens: 7 };
  const chunk = (delta: JsonObject, finish_reason: string | null = null) => [{ index: 0, delta, finish_reason }];
  const args = JSON.stringify(tool.arguments);
  const choices = turn === 1 ? [
    chunk({ role: "assistant", tool_calls: [{ index: 0, id: callID, type: "function", function: { name: tool.name, arguments: args.slice(0, 4) } }] }),
    chunk({ tool_calls: [{ index: 0, function: { arguments: args.slice(4) } }] }),
    chunk({}, "tool_calls"),
  ] : [chunk({ role: "assistant", content: chatReadDone }), chunk({}, "stop")];
  const base = { id: `chatcmpl-agent-read-${turn}`, created: 1700000000, object: "chat.completion.chunk", model };
  response.writeHead(200, { "content-type": "text/event-stream" });
  response.end([...choices.map(choices => ({ ...base, choices })), { ...base, choices: [], usage }]
    .map(event => `data: ${JSON.stringify(event)}\n\n`).join("") + "data: [DONE]\n\n");
}

export async function startChatReadBackend({ key, model, marker, tool, wrongMarker }: {
  key: string; model: string; marker: string; tool: ReadTool; wrongMarker?: ChatReadMarkerControl;
}) {
  const markerToken = /^gateway_marker_[a-f0-9]{32}$/;
  const plan = JSON.stringify({ model, tool });
  if (!markerToken.test(marker) || plan.includes(marker)) throw new Error("invalid or disclosed read marker");
  if (wrongMarker && (!markerToken.test(wrongMarker.marker) || wrongMarker.marker === marker || plan.includes(wrongMarker.marker) ||
      wrongMarker.content.includes(marker) || !wrongMarker.content.match(/[a-zA-Z0-9_-]+/g)?.includes(wrongMarker.marker))) {
    throw new Error("invalid controlled read marker");
  }
  const callID = `call_read_${randomUUID().replaceAll("-", "")}`;
  const statuses: number[] = [];
  const issues: Issue[] = [];
  let requestCount = 0;
  let offered = false;
  const server = await serveLoopback(async (req, res) => {
    const turn = ++requestCount;
    const refuse = (issue: Issue, status = 400) => {
      issues.push(issue);
      statuses.push(status);
      reject(res, status, issue);
    };
    if (req.method !== "POST" || req.url !== nativePath) return refuse("route", 404);
    if (req.headers.authorization !== `Bearer ${key}` || req.headers["x-api-key"] !== undefined) return refuse("credential", 401);
    if (turn > 2 || (turn === 2 && !offered)) return refuse("unexpected-turn");
    let body: JsonObject | undefined;
    try { body = object(JSON.parse((await readBody(req)).toString("utf8"))); }
    catch { return refuse("request-body"); }
    if (!body) return refuse("request-body");
    if (body.model !== model || body.stream !== true) return refuse("model-or-stream");
    if (turn === 1) {
      const issue = initialIssue(body, marker, tool, wrongMarker?.marker);
      if (issue) return refuse(issue);
      offered = true;
    } else {
      const issue = verifyChatReadContinuation(body, { marker, callID, tool, wrongMarker });
      if (issue) return refuse(issue);
    }
    statuses.push(200);
    stream(res, model, turn, tool, callID);
  });
  return { url: server.origin + "/v1", callID, close: server.close, evidence: (): Evidence => ({ requestCount, statuses: [...statuses], issues: [...issues] }) };
}

export async function startChatReadIngress(mountedBaseURL: string, { token, model, marker, tool, signal }: {
  token: string; model: string; marker: string; tool: ReadTool; signal: AbortSignal;
}) {
  signal.throwIfAborted();
  const { hostname, port, pathname } = chatReadCatalogURL(mountedBaseURL);
  const path = pathname + chatPath;
  const statuses: number[] = [];
  const issues: Issue[] = [];
  let requestCount = 0;
  const server = await serveLoopback(async (req, res) => {
    const turn = ++requestCount;
    const refuse = (issue: Issue, status = 400) => {
      issues.push(issue);
      reject(res, status, issue);
    };
    if (req.method !== "POST" || req.url !== path) return refuse("route", 404);
    if (req.headers.authorization !== `Bearer ${token}` || req.headers["x-api-key"] !== undefined) return refuse("credential", 401);
    if (turn > 2) return refuse("unexpected-turn");
    let body: Buffer;
    let parsed: JsonObject | undefined;
    try {
      body = await readBody(req);
      parsed = object(JSON.parse(body.toString("utf8")));
    } catch { return refuse("request-body"); }
    if (!parsed) return refuse("request-body");
    if (parsed.model !== model || parsed.stream !== true) return refuse("model-or-stream");
    if (turn === 1) {
      const issue = initialIssue(parsed, marker, tool);
      if (issue) return refuse(issue);
    }
    try {
      const forward = request({ hostname, port, path, method: "POST", agent: false,
        signal: AbortSignal.any([signal, AbortSignal.timeout(requestTimeout)]), headers: {
          authorization: req.headers.authorization, "content-type": "application/json", "content-length": body.length,
        },
      });
      const disconnect = () => { if (!res.writableFinished) forward.destroy(); };
      res.once("close", disconnect);
      forward.end(body);
      try {
        const [reply] = await once(forward, "response") as [IncomingMessage];
        const status = reply.statusCode ?? 502;
        res.writeHead(status, { "content-type": reply.headers["content-type"] ?? "application/octet-stream" });
        await pipeline(reply, res);
        statuses.push(status);
      } finally { res.off("close", disconnect); }
    } catch {
      issues.push("mounted-transport");
      if (!res.headersSent) reject(res, 502, "mounted-transport");
      else res.destroy();
    }
  });
  return { url: server.origin + pathname, close: server.close, evidence: (): Evidence => ({ requestCount, statuses: [...statuses], issues: [...issues] }) };
}

export function chatReadPassed(ingress: Evidence, native: Evidence) {
  return [ingress, native].every(evidence => evidence.requestCount === 2 && evidence.issues.length === 0 &&
    isDeepStrictEqual(evidence.statuses, [200, 200]));
}
