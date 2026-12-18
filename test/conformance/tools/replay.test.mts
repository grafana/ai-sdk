import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { captureInboundDriver } from "./gateway-inbound.mts";
import { fixtureResponse, loadReplayFixture, replayInputFiles, replayRequestErrors, replayStreamingErrors, startReplay, startReplayServer } from "./replay.mts";

test("replay isolates multi-step attempts and captures extra requests", async () => {
  const dir = mkdtempSync(join(tmpdir(), "replay-unit-"));
  try {
    writeFileSync(join(dir, "config.yaml"), "model: test\n");
    writeFileSync(join(dir, "input-1.chunks.txt"), '{"type":"first"}\n');
    writeFileSync(join(dir, "input-2.chunks.txt"), '{"type":"second"}\n');
    const tc = { name: "unit", dir, provider: "anthropic" };
    const first = await startReplay(tc);
    const second = await startReplay(tc);
    const call = (url: string) => fetch(`${url}/v1/messages`, { method: "POST", headers: { "x-api-key": "secret" }, body: '{"model":"test"}' });
    try {
      assert.match(await (await call(first.url)).text(), /first/);
      assert.match(await (await call(first.url)).text(), /second/);
      assert.match(await (await call(second.url)).text(), /first/);
      assert.equal((await call(first.url)).status, 500);
      assert.equal(first.requests.length, 3);
      assert.equal(second.requests.length, 1);
      first.deactivate();
      second.deactivate();
      assert.deepEqual(first.errors, ["anthropic replay received an extra request for unit"]);
      assert.deepEqual(second.errors, ["anthropic replay consumed 1 of 2 inputs for unit"]);
      assert.equal(first.requests[0].path, "/v1/messages");
      assert.equal(first.requests[0].headers["x-api-key"], "<redacted>");
    } finally { await first.close(); await second.close(); }
    await assert.rejects(call(first.url));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

async function incompleteRequest(url: string) {
  const pending = request(url, { method: "POST", headers: { expect: "100-continue", "content-length": "2" } });
  pending.on("error", () => {});
  const admitted = once(pending, "continue");
  pending.flushHeaders();
  await admitted;
  pending.write("{");
  return pending;
}

test("direct replay rejects an uncompleted request after serving every input", { timeout: 3000 }, async () => {
  const dir = mkdtempSync(join(tmpdir(), "replay-incomplete-"));
  try {
    writeFileSync(join(dir, "config.yaml"), "model: test\noperation: generate\n");
    writeFileSync(join(dir, "input.response.json"), "{}");
    const replay = await startReplay({ name: "unit", dir, provider: "anthropic" });
    try {
      assert.equal(await (await fetch(replay.url, { method: "POST", body: "{}" })).text(), "{}");
      const pending = await incompleteRequest(replay.url);
      try {
        const closing = replay.close();
        await closing;
        assert.equal(replay.close(), closing);
        assert.equal(replay.requestCount, 2);
        assert.equal(replay.requests.length, 1);
        assert.match(replayRequestErrors(replay).join("\n"), /captured 1 of 2 native requests\n.*incomplete request/);
      } finally { pending.destroy(); }
    } finally { await replay.close(); }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("a later request cannot consume a response ahead of an incomplete body", { timeout: 3000 }, async () => {
  const server = await startReplayServer("anthropic");
  const session = server.activate("out-of-order", { unary: false, responses: [Buffer.from("first"), Buffer.from("second")] });
  try {
    const pending = await incompleteRequest(server.url);
    try {
      const later = await fetch(server.url, { method: "POST", body: "{}" });
      await later.text();
      assert.equal(later.status, 409);
      assert.equal(session.requestCount, 2);
      assert.deepEqual(session.requests, []);
      assert.match(replayRequestErrors(session).join("\n"), /captured 0 of 2 native requests\n.*overlapping request/);
    } finally { pending.destroy(); }
  } finally { await server.close(); }
});

test("closing replay prevents further row activation", async () => {
  const server = await startReplayServer("anthropic");
  const fixture = { unary: true, responses: [Buffer.from("{}")] };
  const closing = server.close();
  try {
    assert.throws(() => server.activate("during-close", fixture), /closed/);
    await closing;
    assert.throws(() => server.activate("after-close", fixture), /closed/);
  } finally { await closing; }
});

test("replay frames SSE and Bedrock while retaining unary JSON", async () => {
  assert.equal(fixtureResponse(Buffer.from('{"type":"text"}\n'), "anthropic", "fixture").toString(), 'event: text\ndata: {"type":"text"}\n\n');
  assert.equal(fixtureResponse(Buffer.from('{"type":"text"\n'), "openai", "fixture").toString(), 'event: unknown\ndata: {"type":"text"\n\n');
  assert.equal(fixtureResponse(Buffer.from('{}\n'), "openai-compatible", "fixture").toString(), 'event: unknown\ndata: {}\n\n');
  const frame = fixtureResponse(Buffer.from('{"contentBlockDelta":{"delta":{"text":"hi"}}}\n'), "bedrock", "fixture");
  assert.equal(frame.readUInt32BE(0), frame.length);
  assert.match(frame.toString(), /contentBlockDelta/);
  assert.throws(() => fixtureResponse(Buffer.from('{"first":{},"second":{}}\n'), "bedrock", "fixture"), /fixture:1:/);
  assert.throws(() => fixtureResponse(Buffer.from([255]), "bedrock", "fixture"), /fixture:1:/);
  const dir = mkdtempSync(join(tmpdir(), "replay-unary-"));
  try {
    writeFileSync(join(dir, "config.yaml"), "model: test\noperation: generate\n");
    writeFileSync(join(dir, "input.response.json"), '{"output":"unit"}');
    const replay = await startReplay({ name: "unit", dir, provider: "bedrock" });
    try {
      const response = await fetch(replay.url, { method: "POST", body: "{}" });
      assert.equal(response.headers.get("content-type"), "application/json");
      assert.deepEqual(await response.json(), { output: "unit" });
    } finally { await replay.close(); }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("shared replay serves only the active row and reports requests outside it", async () => {
  const dir = (name: string, file: string, contents: string | Buffer) => {
    const path = mkdtempSync(join(tmpdir(), `replay-${name}-`));
    writeFileSync(join(path, "config.yaml"), "model: test\n");
    writeFileSync(join(path, file), contents);
    return path;
  };
  const raw = Buffer.from('\ufeff: comment\r\nevent: original\r\ndata: {\r\ndata: "n":9007199254740993}\r\n\r\ndata: [DONE]\n\n');
  const first = { name: "first", dir: dir("first", "input.chunks.txt", '{"type":"first"}\n'), provider: "anthropic" };
  const second = { name: "second", dir: dir("second", "input.sse", raw), provider: "anthropic" };
  const server = await startReplayServer("anthropic");
  const call = () => fetch(`${server.url}/v1/messages`, { method: "POST", body: '{"model":"test"}' });
  try {
    assert.equal((await call()).status, 409);
    const a = server.activate("row-a", loadReplayFixture(first));
    assert.throws(() => server.activate("row-b", loadReplayFixture(second)), /already serving row-a/);
    assert.match(await (await call()).text(), /first/);
    assert.equal((await call()).status, 500);
    server.deactivate();
    assert.equal((await call()).status, 409);
    const b = server.activate("row-b", loadReplayFixture(second));
    const response = await call();
    assert.equal(response.headers.get("content-type"), "text/event-stream");
    assert.deepEqual(Buffer.from(await response.arrayBuffer()), raw);
    assert.throws(() => loadReplayFixture({ ...second, provider: "bedrock" }), /does not support raw SSE/);
    server.deactivate();
    assert.equal(a.requestCount, 2);
    assert.equal(b.requestCount, 1);
    assert.equal(a.requests.length, 2);
    assert.equal(b.requests.length, 1);
    assert.deepEqual(a.errors, ["anthropic replay received an extra request for row-a"]);
    assert.deepEqual(b.errors, []);
    assert.equal(server.stray.length, 2);
    assert.match(server.stray[0], /outside its row \(after no row\)/);
    assert.match(server.stray[1], /outside its row \(after row-a\)/);
    assert.throws(() => loadReplayFixture({ name: "empty", dir: mkdtempSync(join(tmpdir(), "replay-empty-")), provider: "anthropic" }), /no replay inputs found/);
  } finally {
    await server.close();
    for (const path of [first.dir, second.dir]) rmSync(path, { recursive: true, force: true });
  }
});

test("synthetic replay preserves declared HTTP status, body and allowlisted headers", async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  const body = Buffer.from('{"error":{"message":"synthetic quota failure"}}\n');
  const session = replay.activate("synthetic quota", { unary: false, responses: [body], http: [{ status: 429, headers: {
    "Content-Type": "application/json; charset=utf-8", "Retry-After": "17", "X-Request-ID": "req_test",
    "X-RateLimit-Remaining-Requests": "0", "Anthropic-RateLimit-Tokens-Reset": "2026-01-01T00:00:00Z", "X-Amzn-Errortype": "ThrottlingException",
    "Set-Cookie": "should-not-replay", "Authorization": "should-not-replay", "Content-Length": "2",
  } }] }, 1_000);
  const response = await fetch(replay.url, { method: "POST", body: "{}" });
  assert.equal(response.status, 429);
  assert.equal(response.headers.get("content-type"), "application/json; charset=utf-8");
  assert.equal(response.headers.get("retry-after"), "17");
  assert.equal(response.headers.get("x-request-id"), "req_test");
  assert.equal(response.headers.get("x-ratelimit-remaining-requests"), "0");
  assert.equal(response.headers.get("anthropic-ratelimit-tokens-reset"), "2026-01-01T00:00:00Z");
  assert.equal(response.headers.get("x-amzn-errortype"), "ThrottlingException");
  assert.equal(response.headers.get("set-cookie"), null);
  assert.equal(response.headers.get("authorization"), null);
  assert.deepEqual(Buffer.from(await response.arrayBuffer()), body);
  assert.deepEqual(session.streaming, []);
  replay.deactivate();
  assert.deepEqual(replayRequestErrors(session), []);
});

test("synthetic replay refuses nonempty fixtures for bodyless statuses", async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  for (const status of [204, 205, 304]) {
    const fixture = { unary: false, responses: [Buffer.from("{}")], http: [{ status }] };
    assert.throws(() => replay.activate("synthetic invalid body", fixture), /cannot carry a response body/);
    fixture.responses[0] = Buffer.alloc(0);
    const session = replay.activate("synthetic no body", fixture, 1_000);
    const response = await fetch(replay.url, { method: "POST", body: "{}" });
    assert.equal(response.status, status);
    assert.equal(await response.text(), "");
    assert.deepEqual(session.streaming, []);
    replay.deactivate();
    assert.deepEqual(replayRequestErrors(session), []);
  }
});

test("synthetic SSE replay holds each exchange after its first data event without altering bytes", { timeout: 5_000 }, async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  const first = Buffer.from('\ufeff: synthetic comment\r\n\r\n\ufeffdata: unknown field\r\n\r\nid: 1\r\ndata: {\r\ndata: "text":"é"}\r\n\r\n');
  const rest = Buffer.from('data: {"type":"error"}\n\ndata: [DONE]\r\r');
  const responseBytes = Buffer.concat([first, rest]);
  const session = replay.activate("synthetic streaming", { unary: false, responses: [responseBytes, responseBytes] }, 2_000);
  for (const exchange of [1, 2]) {
    const response = await fetch(replay.url, { method: "POST", body: "{}" });
    assert.equal(response.status, 200);
    const reader = response.body!.getReader();
    let received = Buffer.alloc(0);
    do {
      const { value, done } = await reader.read();
      assert.ok(!done);
      received = Buffer.concat([received, value]);
    } while (received.length < first.length);
    assert.deepEqual(received, first);
    assert.equal(session.reportClientEvent?.(exchange + 1), false);
    assert.equal(session.reportClientEvent?.(exchange), true);
    assert.equal(session.reportClientEvent?.(exchange), false);
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      received = Buffer.concat([received, value]);
    }
    assert.deepEqual(received, responseBytes);
  }
  replay.deactivate();
  assert.deepEqual(replayStreamingErrors(session), []);
  assert.deepEqual(replayRequestErrors(session), []);
});

test("OpenAI Responses replay sends the lifecycle prefix before holding captured output", async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  const path = join(import.meta.dirname, "..", "testdata", "inbound-captures", "openai-second-run", "responses-max-output-tokens", "input-1.sse");
  const body = readFileSync(path);
  const separator = Buffer.from("\n\n");
  const first = body.indexOf(separator);
  const second = body.indexOf(separator, first + separator.length);
  assert.ok(first >= 0 && second > first);
  const prefix = body.subarray(0, second + separator.length);
  assert.ok(/event: response\.created[\s\S]+event: response\.in_progress/.test(prefix.toString()), "capture lacks the Responses lifecycle prefix");
  const session = replay.activate("captured Responses preflight", { unary: false, responses: [body], holdAfter: "response.in_progress" }, 2_000);
  const response = await fetch(replay.url, { method: "POST", body: "{}" });
  const reader = response.body!.getReader();
  let received = Buffer.alloc(0);
  while (received.length < prefix.length) {
    const { value, done } = await reader.read();
    assert.ok(!done);
    received = Buffer.concat([received, value]);
  }
  assert.ok(received.equals(prefix), "replay sent bytes beyond the lifecycle prefix before the receipt");
  assert.equal(session.reportClientEvent?.(1), true);
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    received = Buffer.concat([received, value]);
  }
  assert.ok(received.equals(body), "replay changed the captured Responses bytes");
  replay.deactivate();
  assert.deepEqual([...replayStreamingErrors(session), ...replayRequestErrors(session)], []);
});

test("a synthetic SDK receipt after the deadline cannot beat the timeout callback", { timeout: 5_000 }, async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  const body = Buffer.from("data: {}\n\ndata: [DONE]\n\n");
  const session = replay.activate("synthetic overdue receipt", { unary: false, responses: [body] }, 3_000);
  const response = await fetch(replay.url, { method: "POST", body: "{}" });
  const reader = response.body!.getReader();
  assert.equal(Buffer.from((await reader.read()).value!).toString(), "data: {}\n\n");
  const overdue = performance.now() + 3_000;
  const clock = t.mock.method(performance, "now", () => overdue);
  try { assert.equal(session.reportClientEvent?.(1), false); }
  finally { clock.mock.restore(); }
  await assert.rejects(reader.read());
  assert.match(replayStreamingErrors(session).join(), /exchange 1: no SDK event within 3000 ms/);
});

test("synthetic whole-response buffering fails the first-event gate", { timeout: 5_000 }, async t => {
  const replay = await startReplayServer("openai");
  t.after(replay.close);
  const first = Buffer.from('data: {"id":"test","model":"test","created":1,"choices":[{"index":0,"delta":{"role":"assistant"}}]}\n\n');
  const session = replay.activate("synthetic buffering control", { unary: false, responses: [Buffer.concat([first, Buffer.from('data: [DONE]\n\n')])] }, 1_000);
  const upstreamChunks: Buffer[] = [];
  const proxy = createServer(async (req, res) => {
    req.resume();
    try {
      const upstream = await fetch(replay.url, { method: "POST", body: "{}" });
      for await (const chunk of upstream.body!) upstreamChunks.push(Buffer.from(chunk));
      res.writeHead(upstream.status, { "content-type": "text/event-stream" }).end(Buffer.concat(upstreamChunks));
    } catch {
      res.writeHead(502).end();
    }
  });
  t.after(() => new Promise<void>(resolve => proxy.close(() => resolve())));
  proxy.listen(0, "127.0.0.1");
  await once(proxy, "listening");
  const address = proxy.address();
  assert.ok(address && typeof address !== "string");
  let delivered = false;
  const execution = { invoked: false };
  const capture = await captureInboundDriver(execution, process.execPath, ["--import", "tsx", "gateway-chat-node.mts"], {
    signal: t.signal, cwd: import.meta.dirname,
    input: { baseURL: `http://127.0.0.1:${address.port}/v1/`, token: "test", reportFirstEvent: true,
      request: { model: "test", messages: [{ role: "user", content: "test" }], stream: true } },
    firstEvent: () => {
      delivered = true;
      session.reportClientEvent?.(1);
    },
  });
  assert.equal(execution.invoked, true);
  assert.deepEqual(Buffer.concat(upstreamChunks), first);
  assert.equal(delivered, false);
  assert.ok(capture && typeof capture === "object" && "completed" in capture);
  assert.equal(capture.completed, false);
  assert.match(replayStreamingErrors(session).join(), /exchange 1: no SDK event within 1000 ms while the native SSE response was held open/);
  assert.equal(session.reportClientEvent?.(1), false);
  replay.deactivate();
  assert.deepEqual(replayRequestErrors(session), []);
});

test("replay inputs fail closed on mixed layouts and numbering gaps", () => {
  const layout = (...files: string[]) => {
    const dir = mkdtempSync(join(tmpdir(), "replay-layout-"));
    for (const file of files) writeFileSync(join(dir, file), "{}\n");
    try { return replayInputFiles(dir); } finally { rmSync(dir, { recursive: true, force: true }); }
  };
  assert.deepEqual(layout("input.response.json", "config.yaml"), ["input.response.json"]);
  assert.deepEqual(layout("input.chunks.txt"), ["input.chunks.txt"]);
  assert.deepEqual(layout("input-2.chunks.txt", "input-1.chunks.txt", "input-10.chunks.txt", ...Array.from({ length: 7 }, (_, i) => `input-${i + 3}.chunks.txt`)).slice(0, 3), ["input-1.chunks.txt", "input-2.chunks.txt", "input-3.chunks.txt"]);
  assert.throws(() => layout("input.response.json", "input.chunks.txt"), /cannot be combined/);
  assert.throws(() => layout("input.chunks.txt", "input-1.chunks.txt"), /cannot be combined/);
  assert.throws(() => layout("input-1.chunks.txt", "input-3.chunks.txt"), /missing input-2.chunks.txt/);
  assert.deepEqual(layout("input-2.sse", "input-1.sse"), ["input-1.sse", "input-2.sse"]);
  assert.throws(() => layout("input.sse", "input.chunks.txt"), /cannot be combined/);
  assert.throws(() => layout("input.response.json", "input.sse"), /cannot be combined/);
  assert.throws(() => layout("input-1.sse", "input-2.chunks.txt"), /missing input-2.sse/);
  assert.throws(() => layout("config.yaml"), /no replay inputs found/);
});
