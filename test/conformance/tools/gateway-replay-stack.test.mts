import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { connect as connectTLS } from "node:tls";
import { command, type Run } from "./gateway-command.mts";
import { bedrockReplayCredentials, nativeProxyCertificate } from "./gateway-native-replay.mts";
import { listenForGrafana, stageReplay, startReplayStack } from "./gateway-replay-stack.mts";
import type { ReplayCommand, ReplayFinish, ReplayPorts } from "./gateway-replay-sidecar.mts";
import { loadReplayFixture, replayRequestErrors, type ReplaySession } from "./replay.mts";

const signal = new AbortController().signal;
const local = "127.0.0.1";

async function connectProxy(port: number, authority: string) {
  const req = request({ host: local, port, path: authority, method: "CONNECT" });
  req.end();
  return once(req, "connect");
}

test("bundled sidecar replays native OpenAI over TLS and requires Bedrock signatures", { timeout: 15_000 }, async t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-replay-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const entry = await stageReplay(directory);
  const socketPath = join(directory, "control.sock");
  const child = spawn(process.execPath, [entry, "serve", local, socketPath], { stdio: "ignore" });
  const closed = once(child, "close");
  t.after(async () => { child.kill("SIGKILL"); await closed; });
  const send = async <T,>(input: ReplayCommand): Promise<T> => JSON.parse(await command(process.execPath, [entry, "send", socketPath], { input, timeout: 7_000 }));
  const credentials = bedrockReplayCredentials();
  const { host, providers, proxy } = await send<ReplayPorts>({ operation: "start", providers: ["anthropic", "bedrock", "openai"], credentials });
  assert.equal(host, local);
  const activate = (provider: string, row: string, dir = join(import.meta.dirname, `../${provider}/recorded/simple-text`)) => {
    const fixture = loadReplayFixture({ provider, dir, name: row });
    return send({ operation: "activate", provider, row, fixture: { unary: fixture.unary, responses: fixture.responses.map(response => response.toString("base64")) } });
  };
  const endpoint = `http://${local}:${providers.anthropic}/v1/messages`;
  const raw = join(directory, "raw");
  mkdirSync(raw);
  writeFileSync(join(raw, "config.yaml"), '{"model":"fixture"}');
  writeFileSync(join(raw, "input.sse"), ': comment\r\nevent: message_stop\r\ndata: {}\r\n\r\n');
  const unary = join(import.meta.dirname, "../anthropic/upstream/unary-text-generation");
  for (const { dir, input, contentType } of [
    { dir: raw, input: "input.sse", contentType: "text/event-stream" },
    { dir: unary, input: "input.response.json", contentType: "application/json" },
  ]) {
    await activate("anthropic", input, dir);
    const response = await fetch(endpoint, { method: "POST", body: "{}" });
    assert.equal(response.status, 200);
    assert.equal(response.headers.get("content-type"), contentType);
    assert.deepEqual(Buffer.from(await response.arrayBuffer()), readFileSync(join(dir, input)));
    assert.deepEqual(replayRequestErrors(await send<ReplaySession>({ operation: "deactivate", provider: "anthropic" })), []);
  }
  const unavailable = Buffer.from('{"error":"synthetic unavailable"}');
  await send({ operation: "activate", provider: "anthropic", row: "synthetic error",
    fixture: { unary: false, responses: [unavailable.toString("base64")], http: [{ status: 503, headers: { "retry-after": "2" } }] } });
  const errorResponse = await fetch(endpoint, { method: "POST", body: "{}" });
  assert.equal(errorResponse.status, 503);
  assert.equal(errorResponse.headers.get("retry-after"), "2");
  assert.deepEqual(Buffer.from(await errorResponse.arrayBuffer()), unavailable);
  assert.deepEqual(replayRequestErrors(await send<ReplaySession>({ operation: "deactivate", provider: "anthropic" })), []);

  for (const row of ["go", "typescript"]) {
    await activate("anthropic", row);
    const response = await fetch(endpoint, { method: "POST", body: '{"model":"fixture"}' });
    assert.equal(response.status, 200);
    assert.match(await response.text(), /^event: message_start/m);
    const session = await send<ReplaySession>({ operation: "deactivate", provider: "anthropic" });
    assert.equal(session.requestCount, 1);
    assert.equal(session.requests[0].bodyJSON, '{"model":"fixture"}');
    assert.deepEqual(replayRequestErrors(session), []);
  }
  const stray = await fetch(endpoint, { method: "POST", body: "{}" });
  assert.equal(stray.status, 409);
  await stray.text();

  await activate("anthropic", "incomplete");
  const pending = request(endpoint, { method: "POST", headers: { expect: "100-continue", "content-length": 2 } });
  t.after(() => { pending.destroy(); });
  const continued = once(pending, "continue");
  pending.flushHeaders();
  await continued;
  const incomplete = await send<ReplaySession>({ operation: "deactivate", provider: "anthropic" });
  assert.equal(incomplete.requestCount, 1);
  assert.deepEqual(incomplete.requests, []);
  assert.match(replayRequestErrors(incomplete).join("\n"), /captured 0 of 1 native requests\n.*incomplete request/);
  const lateResponse = once(pending, "response");
  pending.end("{}");
  const [late] = await lateResponse;
  assert.equal(late.statusCode, 409);
  const drained = once(late, "end");
  late.resume();
  await drained;

  assert.ok(proxy);
  const [denied, deniedSocket] = await connectProxy(proxy, "api.anthropic.com:443");
  assert.equal(denied.statusCode, 403);
  deniedSocket.destroy();

  await activate("openai", "native-https");
  const [openAIResponse, openAISocket] = await connectProxy(proxy, "api.openai.com:443");
  assert.equal(openAIResponse.statusCode, 200);
  const openAITLS = connectTLS({ socket: openAISocket, servername: "api.openai.com", ca: readFileSync(nativeProxyCertificate) });
  t.after(() => { openAITLS.destroy(); });
  await once(openAITLS, "secureConnect");
  assert.equal(openAITLS.authorized, true);
  openAITLS.write("POST /v1/responses HTTP/1.1\r\nHost: api.openai.com\r\nContent-Length: 2\r\nAuthorization: Bearer synthetic-key\r\nConnection: close\r\n\r\n{}");
  const openAIChunks: Buffer[] = [];
  for await (const chunk of openAITLS) openAIChunks.push(chunk);
  const openAIReply = Buffer.concat(openAIChunks).toString();
  assert.match(openAIReply, /^HTTP\/1.1 200/);
  assert.match(openAIReply, /response\.completed/);
  const openAI = await send<ReplaySession>({ operation: "deactivate", provider: "openai" });
  assert.equal(openAI.requestCount, 1);
  assert.equal(openAI.requests[0].bodyJSON, "{}");
  assert.deepEqual(replayRequestErrors(openAI), []);

  await activate("bedrock", "bad-signature");
  const servername = "bedrock-runtime.us-east-2.amazonaws.com";
  const [accepted, acceptedSocket] = await connectProxy(proxy, `${servername}:443`);
  assert.equal(accepted.statusCode, 200);
  const tls = connectTLS({ socket: acceptedSocket, servername, ca: readFileSync(nativeProxyCertificate) });
  await once(tls, "secureConnect");
  assert.equal(tls.authorized, true);
  tls.write(`POST /model/m/converse-stream HTTP/1.1\r\nHost: ${servername}\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}`);
  const chunks: Buffer[] = [];
  for await (const chunk of tls) chunks.push(chunk);
  assert.match(Buffer.concat(chunks).toString(), /^HTTP\/1.1 400/);
  const rejected = await send<ReplaySession>({ operation: "deactivate", provider: "bedrock" });
  assert.equal(rejected.requestCount, 1);
  assert.deepEqual(rejected.requests, []);
  assert.match(replayRequestErrors(rejected).join("\n"), /expected scoped SigV4/);
  const finished = await send<ReplayFinish>({ operation: "finish" });
  assert.deepEqual(finished.errors, []);
  assert.deepEqual(finished.stray, [
    "anthropic replay received POST /v1/messages outside its row (after typescript)",
    "anthropic replay received POST /v1/messages outside its row (after incomplete)",
  ]);
});

test("host loopback tunnel streams the response before backend close and tears down keepalive sockets", { timeout: 15_000 }, async t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-tunnel-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const entry = await stageReplay(directory);
  const backend = createServer((_request, response) => { response.write("first event\n"); });
  backend.listen(0, local);
  await once(backend, "listening");
  t.after(() => { backend.close(); backend.closeAllConnections(); });
  const address = backend.address();
  assert.ok(address && typeof address !== "string");
  const access = await listenForGrafana(() => spawn(process.execPath, [entry, "tunnel", local, String(address.port)]));
  try {
    assert.equal(new URL(access.url).hostname, local);
    const response = await fetch(access.url);
    const reader = response.body!.getReader();
    assert.equal(new TextDecoder().decode((await reader.read()).value), "first event\n");
  } finally { await access.close(); }
});

test("ambiguous replay creation removes the sidecar before its internal network", async () => {
  const calls: string[][] = [];
  const run: Run = async (_file, args) => {
    calls.push(args);
    if (args[0] === "run") throw new Error("ambiguous start");
    return "";
  };
  const image = { requested: "node:24-alpine", id: "sha256:fixture", digests: [], platform: "linux/arm64" as const };
  await assert.rejects(startReplayStack({ image, providers: ["anthropic"], credentials: bedrockReplayCredentials(), signal, run }), /ambiguous start/);
  const [network, sidecar, removeSidecar, removeNetwork] = calls;
  assert.deepEqual(network.slice(0, -1), ["network", "create", "--driver", "bridge", "--internal", "--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated"]);
  assert.ok(sidecar.includes(network.at(-1)!) && sidecar.includes("replay"));
  assert.ok(sidecar.includes(image.id) && sidecar.includes(image.platform));
  assert.equal(sidecar.filter(arg => arg === "--volume").length, 1);
  assert.match(sidecar[sidecar.indexOf("--volume") + 1], /:\/replay:ro,z$/);
  assert.ok(!sidecar.some(arg => ["--publish", "--add-host", "--privileged"].includes(arg) || arg.includes("docker.sock")));
  assert.deepEqual(removeSidecar, ["rm", "--force", sidecar[sidecar.indexOf("--name") + 1]]);
  assert.deepEqual(removeNetwork, ["network", "rm", network.at(-1)]);
});
