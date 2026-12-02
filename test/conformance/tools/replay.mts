import { createServer, type IncomingHttpHeaders } from "node:http";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { normalizeRequestSnapshot, type RequestSnapshot, type TestCase } from "./common.mts";

export function replayAdapter(provider: string) {
  switch (provider) {
    case "anthropic": return { framing: "sse", basePath: "" } as const;
    case "openai":
    case "openai-compatible": return { framing: "sse", basePath: "/v1" } as const;
    case "bedrock": return { framing: "bedrock", basePath: "" } as const;
    default: throw new Error(`missing replay/configuration adapter for provider: ${provider}`);
  }
}

const CRC_TABLE = Array.from({ length: 256 }, (_, i) => {
  let c = i;
  for (let j = 0; j < 8; j++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
function crc32(buffer: Uint8Array) {
  let c = 0xffffffff;
  for (const value of buffer) c = CRC_TABLE[(c ^ value) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}
function header(name: string, value: string) {
  const length = Buffer.alloc(2);
  length.writeUInt16BE(Buffer.byteLength(value));
  return Buffer.concat([Buffer.from([name.length]), Buffer.from(name), Buffer.from([7]), length, Buffer.from(value)]);
}
function bedrockFrame(line: string) {
  const event = JSON.parse(line) as Record<string, unknown>;
  const keys = Object.keys(event);
  if (keys.length !== 1) throw new Error("Bedrock fixture event must contain one key");
  const type = keys[0];
  const headers = Buffer.concat([header(":message-type", "event"), header(":event-type", type), header(":content-type", "application/json")]);
  const payload = Buffer.from(JSON.stringify(event[type]));
  const prelude = Buffer.alloc(12);
  prelude.writeUInt32BE(16 + headers.length + payload.length, 0);
  prelude.writeUInt32BE(headers.length, 4);
  prelude.writeUInt32BE(crc32(prelude.subarray(0, 8)), 8);
  const body = Buffer.concat([prelude, headers, payload]);
  const checksum = Buffer.alloc(4);
  checksum.writeUInt32BE(crc32(body));
  return Buffer.concat([body, checksum]);
}

function extractEventType(line: string): string {
  try {
    return JSON.parse(line).type ?? "unknown";
  } catch {
    return "unknown";
  }
}

export function fixtureResponse(fixture: string, provider: string): Buffer {
  const lines = fixture.split("\n").filter(Boolean);
  if (replayAdapter(provider).framing === "bedrock") return Buffer.concat(lines.map(bedrockFrame));
  return Buffer.from(lines.map(line => `event: ${extractEventType(line)}\ndata: ${line}\n\n`).join(""));
}

export interface ReplayFixture {
  responses: Buffer[];
  unary: boolean;
}

export interface ReplaySession {
  requests: RequestSnapshot[];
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
  const responses = names.map(name => unary ? readFileSync(join(tc.dir, name)) : fixtureResponse(readFileSync(join(tc.dir, name), "utf8"), tc.provider));
  return { responses, unary };
}

export async function startReplayServer(provider: string, host = "127.0.0.1") {
  const adapter = replayAdapter(provider);
  let active: { fixture: ReplayFixture; index: number; session: ReplaySession; checkHeaders?: (headers: IncomingHttpHeaders) => void } | undefined;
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
        current.session.requests.push(normalizeRequestSnapshot(provider, req, Buffer.concat(chunks).toString("utf8")));
        current.checkHeaders?.(req.headers);
      } catch (error) {
        current.session.errors.push(String(error));
        res.writeHead(400).end("Invalid request snapshot");
        return;
      }
      const response = current.fixture.responses[current.index++];
      if (!response) {
        res.writeHead(500).end("No more fixtures");
        return;
      }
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
    activate(row: string, fixture: ReplayFixture, checkHeaders?: (headers: IncomingHttpHeaders) => void): ReplaySession {
      if (active) throw new Error(`${provider} replay is already serving ${previous}`);
      const session: ReplaySession = { requests: [], errors: [] };
      active = { fixture, index: 0, session, checkHeaders };
      previous = row;
      return session;
    },
    deactivate() { active = undefined; },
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
  return { url: server.url, requests: session.requests, errors: session.errors, close: server.close };
}
