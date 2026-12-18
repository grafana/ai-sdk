import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { test } from "node:test";
import { connect as connectTLS } from "node:tls";
import type { Run } from "./gateway-command.mts";
import { bedrockReplayCredentials } from "./gateway-native-replay.mts";
import { openReplayControl } from "./gateway-replay-control.mts";
import { listenForwarded, makeReplayTLS, stageReplay, startReplayStack } from "./gateway-replay-stack.mts";
import type { ReplayCommand, ReplayFinish } from "./gateway-replay-sidecar.mts";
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
  const token = "test-control-token";
  const tokenFile = join(directory, "control-token");
  writeFileSync(tokenFile, token);
  const child = spawn(process.execPath, [entry, "serve", local, "0", tokenFile], { stdio: ["ignore", "pipe", "ignore"] });
  const closed = once(child, "close");
  t.after(async () => { child.kill("SIGKILL"); await closed; });
  const stdout = createInterface({ input: child.stdout });
  const [port] = await once(stdout, "line");
  stdout.close();
  assert.match(port, /^\d+$/);
  const unauthorized = openReplayControl(`http://${local}:${port}`, "wrong-token", 1);
  try { await assert.rejects(unauthorized.request({ operation: "finish" }), /returned 401/); }
  finally { await unauthorized.close(); }
  let connections = 0;
  const access = await listenForwarded(() => {
    connections++;
    if (connections === 1) return spawn(process.execPath, ["-e", "console.error('earlier exec failed'); process.exit(1)"]);
    return spawn(process.execPath, [entry, "tunnel", local, port]);
  });
  const client = openReplayControl(access.url, token, 1);
  t.after(async () => { await client.close(); await access.close(); });
  const send = <T,>(input: ReplayCommand) => client.request<T>(input, signal);
  const credentials = {
    AWS_ACCESS_KEY_ID: "fixture-id", AWS_SECRET_ACCESS_KEY: "fixture-secret",
    AWS_SESSION_TOKEN: "fixture-session", AWS_EC2_METADATA_DISABLED: "true",
  };
  const certificate = await makeReplayTLS(directory, 2, signal);
  const start = { operation: "start", providers: ["anthropic", "bedrock", "openai"], credentials, lanes: 2, tls: certificate.tls } satisfies ReplayCommand;
  const { host, providers, proxy } = await client.start(start, signal, access.lastError);
  assert.equal(access.lastError(), "earlier exec failed");
  await assert.rejects(client.start(start, signal, access.lastError), {
    message: "replay control returned 500: Error: replay sidecar already started",
  });
  assert.equal(host, local);
  const activate = (provider: string, row: string, dir = join(import.meta.dirname, `../${provider}/recorded/simple-text`), instance = provider) => {
    const fixture = loadReplayFixture({ provider, dir, name: row });
    return send({ operation: "activate", provider: instance, row, fixture: { unary: fixture.unary, responses: fixture.responses.map(response => response.toString("base64")) } });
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
  await activate("openai", "other-lane", undefined, "openai-1");
  await Promise.all([443, 4401].map(async (port, lane) => {
    const [response, socket] = await connectProxy(proxy, `api.openai.com:${port}`);
    assert.equal(response.statusCode, 200);
    const tls = connectTLS({ socket, servername: "api.openai.com", ca: certificate.tls.cert });
    t.after(() => { tls.destroy(); });
    await once(tls, "secureConnect");
    assert.equal(tls.authorized, true);
    const body = JSON.stringify({ lane });
    tls.write(`POST /v1/responses HTTP/1.1\r\nHost: api.openai.com\r\nContent-Length: ${body.length}\r\nAuthorization: Bearer synthetic-key\r\nConnection: close\r\n\r\n${body}`);
    const chunks: Buffer[] = [];
    for await (const chunk of tls) chunks.push(chunk);
    const reply = Buffer.concat(chunks).toString();
    assert.match(reply, /^HTTP\/1.1 200/);
    assert.match(reply, /response\.completed/);
    const session = await send<ReplaySession>({ operation: "deactivate", provider: lane === 0 ? "openai" : "openai-1" });
    assert.equal(session.requestCount, 1);
    assert.equal(session.requests[0].bodyJSON, body);
    assert.deepEqual(replayRequestErrors(session), []);
  }));

  const servername = "bedrock-runtime.us-east-3.amazonaws.com";
  for (const region of ["us-east-3", "us-east-2", ""]) {
    await activate("bedrock", `signature:${region}`, undefined, "bedrock-1");
    const [accepted, acceptedSocket] = await connectProxy(proxy, `${servername}:443`);
    assert.equal(accepted.statusCode, 200);
    const tls = connectTLS({ socket: acceptedSocket, servername, ca: certificate.tls.cert });
    t.after(() => { tls.destroy(); });
    await once(tls, "secureConnect");
    assert.equal(tls.authorized, true);
    const signing = region ? [
      `Authorization: AWS4-HMAC-SHA256 Credential=${credentials.AWS_ACCESS_KEY_ID}/20261207/${region}/bedrock/aws4_request, SignedHeaders=host;x-amz-date;x-amz-security-token, Signature=5a24477ffe4042e5e841fc5b855f8b177a296eb83b591756b98fcc4c2da4c538`,
      "X-Amz-Date: 20261207T120000Z", `X-Amz-Security-Token: ${credentials.AWS_SESSION_TOKEN}`, "",
    ].join("\r\n") : "";
    tls.write(`POST /model/m/converse-stream HTTP/1.1\r\nHost: ${servername}\r\n${signing}Content-Length: 2\r\nConnection: close\r\n\r\n{}`);
    const chunks: Buffer[] = [];
    for await (const chunk of tls) chunks.push(chunk);
    const session = await send<ReplaySession>({ operation: "deactivate", provider: "bedrock-1" });
    assert.equal(session.requestCount, 1);
    if (region === "us-east-3") {
      assert.match(Buffer.concat(chunks).toString(), /^HTTP\/1.1 200/);
      assert.equal(session.requests[0].bodyJSON, "{}");
      assert.deepEqual(replayRequestErrors(session), []);
    } else {
      assert.match(Buffer.concat(chunks).toString(), /^HTTP\/1.1 400/);
      assert.deepEqual(session.requests, []);
      assert.match(replayRequestErrors(session).join("\n"), /expected scoped SigV4/);
    }
  }
  const finished = await send<ReplayFinish>({ operation: "finish" });
  assert.deepEqual(finished.errors, []);
  assert.equal(connections, 2, "after the initial failed tunnel, all control operations should reuse one connection");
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
  const access = await listenForwarded(() => spawn(process.execPath, [entry, "tunnel", local, String(address.port)]));
  try {
    assert.equal(new URL(access.url).hostname, local);
    const response = await fetch(access.url);
    const reader = response.body!.getReader();
    assert.equal(new TextDecoder().decode((await reader.read()).value), "first event\n");
  } finally { await access.close(); }
});

test("control tunnel retains diagnostics when Docker exec exits", async () => {
  const access = await listenForwarded(() => spawn(process.execPath, ["-e", "console.error('exec failed'); process.exit(1)"]));
  const client = openReplayControl(access.url, "test-token", 1);
  try {
    await assert.rejects(client.request({ operation: "finish" }));
  } finally {
    await client.close();
    await access.close();
  }
  assert.equal(access.lastError(), "exec failed");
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
