import { createServer, type IncomingMessage } from "node:http";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { loadConfig, normalizeRequestSnapshot, type RequestSnapshot, type TestCase } from "./common.mts";
import { replayBedrockFixture } from "./bedrock-framing.mts";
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
  return replayAdapter(provider).framing === "bedrock" ? replayBedrockFixture(fixture, path) : sseFixtureResponse(fixture);
}

export interface ReplayFixture {
  responses: Buffer[];
  unary: boolean;
}

export interface ReplaySession {
  requests: Array<RequestSnapshot & { bodyJSON: string }>;
  errors: string[];
}

const unaryInput = "input.response.json";
const singleInput = "input.chunks.txt";

export function replayInputFiles(dir: string): string[] {
  const names = readdirSync(dir, { withFileTypes: true })
    .filter(entry => entry.name === unaryInput || (entry.name.startsWith("input") && entry.name.endsWith(".chunks.txt")))
    .map(entry => {
      if (!entry.isFile()) throw new Error(`replay input ${join(dir, entry.name)} is not a regular file`);
      return entry.name;
    })
    .sort();
  if (names.includes(unaryInput) || names.includes(singleInput)) {
    if (names.length !== 1) throw new Error(`${names.includes(unaryInput) ? unaryInput : singleInput} cannot be combined with other replay inputs: ${names.join(", ")}`);
    return names;
  }
  if (!names.length) throw new Error(`no replay inputs found in ${dir}`);
  const ordered = names.map((_, i) => `input-${i + 1}.chunks.txt`);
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

export async function startReplayServer(provider: string, host = "127.0.0.1", checkRequest?: (request: IncomingMessage, body: Buffer) => void) {
  const adapter = replayAdapter(provider);
  let active: { fixture: ReplayFixture; index: number; session: ReplaySession } | undefined;
  let previous = "no row";
  const stray: string[] = [];
  const server = createServer((req, res) => {
    const current = active;
    const chunks: Buffer[] = [];
    req.on("error", error => { (current?.session.errors ?? stray).push(String(error)); res.destroy(); });
    req.on("data", (chunk: Buffer) => chunks.push(chunk));
    req.on("end", () => {
      if (!current || current !== active) {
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
  });
  server.requestTimeout = 10_000;
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, host, () => { server.removeListener("error", reject); resolve(); });
  });
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("missing replay listener address");
  return {
    url: `http://${host}:${address.port}`, stray,
    activate(row: string, fixture: ReplayFixture): ReplaySession {
      if (active) throw new Error(`${provider} replay is already serving ${previous}`);
      const session: ReplaySession = { requests: [], errors: [] };
      active = { fixture, index: 0, session };
      previous = row;
      return session;
    },
    deactivate() {
      if (active && active.index !== active.fixture.responses.length) {
        active.session.errors.push(`${provider} replay consumed ${active.index} of ${active.fixture.responses.length} inputs for ${previous}`);
      }
      active = undefined;
    },
    close: () => new Promise<void>((resolve, reject) => {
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
  return { url: server.url, requests: session.requests, errors: session.errors, deactivate: server.deactivate, close: server.close };
}
