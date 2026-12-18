import { createServer, type IncomingMessage, type RequestListener } from "node:http";
import { createServer as createSecureServer, type ServerOptions } from "node:https";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { loadConfig, normalizeRequestSnapshot, type RequestSnapshot, type TestCase } from "./common.mts";
import { replayBedrockFixture } from "./bedrock-framing.mts";
import { isStreamingInput } from "./fixture-inventory.mts";
import { sseFixtureResponse } from "./sse-fixture.mts";

export function replayAdapter(provider: string) {
  switch (provider) {
    case "anthropic": return { framing: "sse", basePath: "" } as const;
    case "openai":
    case "openai-compatible": return { framing: "sse", basePath: "/v1" } as const;
    case "bedrock": return { framing: "bedrock", basePath: "" } as const;
    default: throw new Error(`missing replay/configuration adapter for provider: ${provider}`);
  }
}

export function fixtureResponse(fixture: Buffer, provider: string, path: string): Buffer {
  const { framing } = replayAdapter(provider);
  if (path.endsWith(".sse")) {
    if (framing !== "sse") throw new Error(`${provider} replay does not support raw SSE inputs: ${path}`);
    return fixture;
  }
  return framing === "bedrock" ? replayBedrockFixture(fixture, path) : sseFixtureResponse(fixture);
}

export interface ReplayFixture {
  responses: Buffer[];
  unary: boolean;
}

export interface ReplaySession {
  requestCount: number;
  requests: Array<RequestSnapshot & { bodyJSON: string }>;
  errors: string[];
}

export function replayRequestErrors(session: ReplaySession): string[] {
  const { requestCount, requests, errors } = session;
  return requestCount === requests.length ? [...errors]
    : [`captured ${requests.length} of ${requestCount} native requests`, ...errors];
}

const unaryInput = "input.response.json";

export function replayInputFiles(dir: string): string[] {
  const names = readdirSync(dir, { withFileTypes: true })
    .filter(entry => entry.name === unaryInput || isStreamingInput(entry.name))
    .map(entry => {
      if (!entry.isFile()) throw new Error(`replay input ${join(dir, entry.name)} is not a regular file`);
      return entry.name;
    })
    .sort();
  const suffix = names.some(name => name.endsWith(".sse")) ? ".sse" : ".chunks.txt";
  const singleInput = "input" + suffix;
  if (names.includes(unaryInput) || names.includes(singleInput)) {
    if (names.length !== 1) throw new Error(`${names.includes(unaryInput) ? unaryInput : singleInput} cannot be combined with other replay inputs: ${names.join(", ")}`);
    return names;
  }
  if (!names.length) throw new Error(`no replay inputs found in ${dir}`);
  const ordered = names.map((_, i) => `input-${i + 1}${suffix}`);
  const missing = ordered.find(name => !names.includes(name));
  if (missing) throw new Error(`numbered replay inputs must be contiguous: missing ${missing} (found ${names.join(", ")})`);
  return ordered;
}

export function loadReplayFixture(tc: TestCase): ReplayFixture {
  const names = replayInputFiles(tc.dir);
  const unary = names[0] === unaryInput;
  const operation = loadConfig(tc.dir).operation;
  if (unary !== (operation === "generate")) throw new Error(`replay input does not match ${operation ?? "stream"} operation in ${tc.dir}`);
  const responses = names.map(name => {
    const path = join(tc.dir, name);
    const data = readFileSync(path);
    return unary ? data : fixtureResponse(data, tc.provider, path);
  });
  return { responses, unary };
}

export async function startReplayServer(provider: string, host = "127.0.0.1", checkRequest?: (request: IncomingMessage, body: Buffer) => void, tls?: Pick<ServerOptions, "cert" | "key">) {
  const adapter = replayAdapter(provider);
  let active: { fixture: ReplayFixture; index: number; session: ReplaySession; pending?: IncomingMessage } | undefined;
  let previous = "no row";
  let closing: Promise<void> | undefined;
  const stray: string[] = [];
  const handle: RequestListener = (req, res) => {
    const current = active;
    if (!current) {
      stray.push(`${provider} replay received ${req.method} ${req.url} outside its row (after ${previous})`);
      req.on("error", () => res.destroy()).resume();
      res.writeHead(409, { Connection: "close" }).end("No active replay row");
      return;
    }
    current.session.requestCount++;
    req.on("error", error => { current.session.errors.push(String(error)); res.destroy(); });
    if (current.pending) {
      current.session.errors.push(`${provider} replay received an overlapping request for ${previous}`);
      req.resume();
      res.writeHead(409, { Connection: "close" }).end("Previous request body is incomplete");
      return;
    }
    current.pending = req;
    const clearPending = () => { if (current.pending === req) current.pending = undefined; };
    req.once("close", clearPending);
    const chunks: Buffer[] = [];
    req.on("data", (chunk: Buffer) => chunks.push(chunk));
    req.on("end", () => {
      clearPending();
      if (current !== active) {
        stray.push(`${provider} replay received ${req.method} ${req.url} outside its row (after ${previous})`);
        res.writeHead(409).end("No active replay row");
        return;
      }
      try {
        const body = Buffer.concat(chunks);
        const bodyJSON = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body);
        checkRequest?.(req, body);
        current.session.requests.push({ ...normalizeRequestSnapshot(provider, req, bodyJSON), bodyJSON });
      } catch (error) {
        current.session.errors.push(String(error));
        res.writeHead(400).end("Invalid request snapshot");
        return;
      }
      const response = current.fixture.responses[current.index];
      if (!response) {
        current.session.errors.push(`${provider} replay received an extra request for ${previous}`);
        res.writeHead(500).end("No more fixtures");
        return;
      }
      current.index++;
      res.writeHead(200, {
        "Content-Type": current.fixture.unary ? "application/json" : adapter.framing === "bedrock" ? "application/vnd.amazon.eventstream" : "text/event-stream",
        "Cache-Control": "no-cache",
      });
      res.end(response);
    });
  };
  const server = tls ? createSecureServer(tls, handle) : createServer(handle);
  server.requestTimeout = 10_000;
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, host, () => { server.removeListener("error", reject); resolve(); });
  });
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("missing replay listener address");
  const deactivate = () => {
    if (!active) return;
    const { fixture, index, pending, session } = active;
    active = undefined;
    if (pending) session.errors.push(`${provider} replay had an incomplete request for ${previous}`);
    if (index !== fixture.responses.length) {
      session.errors.push(`${provider} replay consumed ${index} of ${fixture.responses.length} inputs for ${previous}`);
    }
  };
  return {
    url: `${tls ? "https" : "http"}://${host}:${address.port}`, stray,
    activate(row: string, fixture: ReplayFixture): ReplaySession {
      if (closing) throw new Error(`${provider} replay is closed`);
      if (active) throw new Error(`${provider} replay is already serving ${previous}`);
      const session: ReplaySession = { requestCount: 0, requests: [], errors: [] };
      active = { fixture, index: 0, session };
      previous = row;
      return session;
    },
    deactivate,
    close: () => closing ??= new Promise<void>((resolve, reject) => {
      deactivate();
      server.close(error => error ? reject(error) : resolve());
      server.closeAllConnections();
    }),
  };
}

export type ReplayServer = Awaited<ReturnType<typeof startReplayServer>>;

export async function startReplay(tc: TestCase, host = "127.0.0.1") {
  const fixture = loadReplayFixture(tc);
  const server = await startReplayServer(tc.provider, host);
  const session = server.activate(tc.name, fixture);
  return {
    url: server.url, stray: server.stray,
    get requestCount() { return session.requestCount; },
    requests: session.requests, errors: session.errors, deactivate: server.deactivate, close: server.close,
  };
}
