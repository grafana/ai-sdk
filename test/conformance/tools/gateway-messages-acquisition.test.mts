import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import https from "node:https";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable, Writable } from "node:stream";
import test, { type TestContext } from "node:test";
import { loadConfig, type RequestSnapshot } from "./common.mts";
import { captureMessages, messagesAPIVersion, messagesPath, messagesProtocolForRequest, messagesRecordingModel,
  messagesRequestForRecording } from "./gateway-messages-client.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { generateMessagesExpectation } from "./gateway-generate-inbound.mts";
import { loadMessagesCase } from "./gateway-messages-fixtures.mts";
import { acquisitionMetadataFile, anthropicMessages as protocol, digest } from "./official-profile.mts";
import { acquireOfficialCase, startRecordingProxy } from "./record.mts";
import { loadReplayFixture } from "./replay.mts";

function publicRequest() {
  return messagesRequestForRecording({ model: messagesRecordingModel, prompt: "Say hello in a short sentence.", maxRetries: 0 });
}

const key = "dummy-native-credential-never-sent";
const token = "dummy-loopback-credential-never-forwarded";

function preventNetwork(t: TestContext) {
  const egress = t.mock.method(https, "request", (_options: https.RequestOptions) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) { done(Object.assign(new Error("test outbound blocked"), { code: "ECONNRESET" })); },
  }));
  syncBuiltinESMExports();
  t.after(() => { egress.mock.restore(); syncBuiltinESMExports(); });
  return egress;
}

function proxy(requests: readonly Record<string, unknown>[], onRequest: (request: RequestSnapshot) => void) {
  return startRecordingProxy({ provider: protocol.provider, target: protocol.origin,
    official: { protocol, apiKey: key, proxyToken: token, requests },
    onResponse: () => assert.fail("offline test must not produce acquisition data"),
    onRequest: (_index, snapshot) => onRequest(snapshot),
  });
}

test("official Messages profile admits only the fixed HTTPS route, expected API version and provider key role", async t => {
  const egress = preventNetwork(t);
  const snapshots: RequestSnapshot[] = [];
  const request = publicRequest();
  const tap = await proxy([request], value => snapshots.push(value));
  try {
    const capture = await captureMessages({ baseURL: `http://127.0.0.1:${tap.port}`, token, request }, t.signal);
    assert.equal(capture.completed, false, "offline transport counter is not acquisition evidence");
    assert.equal(tap.requestCount, 1);
    assert.equal(egress.mock.callCount(), 1);
    const options = egress.mock.calls[0].arguments[0];
    assert.ok(typeof options === "object" && "headers" in options && "path" in options);
    assert.equal(options.hostname, "api.anthropic.com");
    assert.equal(options.port, 443);
    assert.equal(options.path, messagesPath);
    assert.equal(options.method, "POST");
    assert.equal(options.rejectUnauthorized, true);
    const headers = options.headers as Record<string, unknown>;
    assert.equal(headers["anthropic-version"], messagesAPIVersion);
    assert.equal(headers.authorization, undefined);
    assert.ok(headers["x-api-key"] === key, "outbound request did not use the native credential role");
    assert.deepEqual(snapshots, [{ method: "POST", path: messagesPath, headers: {
      "anthropic-version": messagesAPIVersion, "content-type": "application/json", "x-api-key": "<redacted>",
    }, body: request }]);
    assert.ok(!JSON.stringify(capture).includes(key) && !JSON.stringify(capture).includes(token));
  } finally {
    await tap.close();
  }
});

test("official Messages blocks sensitive content, wrong API version and undeclared beta before HTTPS", async t => {
  const egress = preventNetwork(t);
  const request = publicRequest();
  const base = (port: number) => `http://127.0.0.1:${port}${messagesPath}`;
  const admitted = () => assert.fail("rejected request must not produce a snapshot");
  await assert.rejects(proxy([{ ...request, messages: [{ role: "user", content: key }] }], admitted), /sensitive-content guard/);
  for (const change of ["sensitive tool result", "wrong API version", "undeclared beta"] as const) {
    const approved: Record<string, unknown>[] = [request];
    const tap = await proxy(approved, admitted);
    try {
      if (change === "sensitive tool result") {
        approved[0] = { ...request, messages: [...request.messages, { role: "user", content: [{
          type: "tool_result", tool_use_id: "toolu_test", content: "witness@example.invalid",
        }] }] };
      }
      const result = await fetch(base(tap.port), { method: "POST", headers: {
        authorization: `Bearer ${token}`, "content-type": "application/json",
        "anthropic-version": change === "wrong API version" ? "2026-10-21" : messagesAPIVersion,
        ...(change === "undeclared beta" ? { "anthropic-beta": "structured-outputs-2025-11-13" } : {}),
      }, body: JSON.stringify(approved[0]) });
      assert.equal(result.status, 400, change);
      assert.ok(!(await result.text()).includes("witness@example.invalid"));
      assert.equal(tap.requestCount, 1);
    } finally {
      await tap.close();
    }
  }
  assert.equal(egress.mock.callCount(), 0);
});

test("Messages proxy rejects a sensitive later arrival independently of invocation preflight", async t => {
  const egress = preventNetwork(t);
  const initial = publicRequest();
  const approved: Record<string, unknown>[] = [initial];
  const snapshots: RequestSnapshot[] = [];
  const tap = await proxy(approved, value => snapshots.push(value));
  try {
    const request = (body: Record<string, unknown>) => fetch(`http://127.0.0.1:${tap.port}${messagesPath}`, {
      method: "POST", headers: { authorization: `Bearer ${token}`, "content-type": "application/json", "anthropic-version": messagesAPIVersion },
      body: JSON.stringify(body),
    });
    const first = await request(initial);
    assert.equal(first.status, 502, "test stub stops the admitted request before network");
    await first.text();
    assert.equal(egress.mock.callCount(), 1);
    const second = { ...initial, messages: [...initial.messages,
      { role: "assistant", content: [{ type: "tool_use", id: "unit-call-id", name: "echo", input: {} }] },
      { role: "user", content: [{ type: "tool_result", tool_use_id: "unit-call-id", content: "witness@example.invalid" }] },
    ] };
    approved.push(second);
    const rejected = await request(second);
    assert.equal(rejected.status, 400);
    assert.ok(!(await rejected.text()).includes("witness@example.invalid"));
    assert.equal(egress.mock.callCount(), 1, "second payload did not attempt HTTPS");
    assert.equal(tap.requestCount, 2);
    assert.equal(snapshots.length, 1);
  } finally {
    await tap.close();
  }
});

test("Messages continuation refuses a sensitive observed-call result before a second SDK invocation or HTTPS dial", async t => {
  const fixtureDir = join(import.meta.dirname, "../anthropic/recorded/tool-call");
  const fixture = loadReplayFixture({ dir: fixtureDir, name: "anthropic/recorded/tool-call", provider: protocol.provider });
  const config = { ...loadConfig(fixtureDir), model: messagesRecordingModel };
  const initial = messagesRequestForRecording(config);
  const scopedProtocol = messagesProtocolForRequest(initial);
  const egress = t.mock.method(https, "request", (_options: https.RequestOptions, response: (message: Readable) => void) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) {
      response(Object.assign(Readable.from([fixture.responses[0]]), { complete: true, statusCode: 200, headers: { "content-type": "text/event-stream" } }));
      done();
    },
  }));
  syncBuiltinESMExports();
  t.after(() => { egress.mock.restore(); syncBuiltinESMExports(); });
  const dir = mkdtempSync(join(tmpdir(), "messages-continuation-guard-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const configBytes = readFileSync(join(fixtureDir, "config.yaml"));
  writeFileSync(join(dir, "config.yaml"), configBytes);
  let sdkInvocations = 0;
  let constructedContinuation = false;
  await assert.rejects(acquireOfficialCase({ tc: { dir, name: "anthropic/recorded/test-continuation-guard", provider: protocol.provider },
    configBytes, protocol: scopedProtocol, model: config.model, apiKey: key, client: { name: "anthropic-node", version: "1.14.0" }, operation: "stream", count: 2,
    execute: invoke => runMessagesExchanges(config, initial, request => {
      if (sdkInvocations === 1) constructedContinuation = JSON.stringify(request.messages).includes("witness@example.invalid");
      return invoke(request, async (input, signal) => {
        sdkInvocations++;
        assert.equal(sdkInvocations, 1, "guard must reject the materialized second body before launching its SDK call");
        const result = await captureMessages(input, signal);
        assert.equal(result.completed, true);
        assert.equal(result.message?.stopReason, "tool_use");
        const call = result.message?.content.find(block => block.type === "tool_use");
        assert.ok(call && "name" in call && call.name);
        config.tools![call.name].mockResults = ["witness@example.invalid"];
        return result;
      });
    }),
  }), /sensitive-content guard/);
  assert.equal(constructedContinuation, true);
  assert.equal(sdkInvocations, 1);
  assert.equal(egress.mock.callCount(), 1, "only the approved first exchange reached the HTTPS stub");
  const wire = egress.mock.calls[0].arguments[0];
  assert.ok(typeof wire === "object" && "headers" in wire);
  assert.equal((wire.headers as Record<string, unknown>)["anthropic-beta"], "structured-outputs-2025-11-13");
  assert.deepEqual(readdirSync(dir), ["config.yaml"]);
});

test("test-only Messages capture retains raw SSE and independently replays it without reframing", async t => {
  const path = join(import.meta.dirname, "../testdata/inbound/anthropic/recorded/messages-text");
  const original = { dir: path, name: "anthropic/recorded/messages-text", provider: protocol.provider };
  const fixture = loadReplayFixture(original);
  const raw = Buffer.concat([Buffer.from(": test relay heartbeat\r\n\r\n"), fixture.responses[0]]);
  const egress = t.mock.method(https, "request", (_options: https.RequestOptions, response: (message: Readable) => void) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) {
      response(Object.assign(Readable.from([raw]), { complete: true, statusCode: 200, headers: { "content-type": "text/event-stream" } }));
      done();
    },
  }));
  syncBuiltinESMExports();
  t.after(() => { egress.mock.restore(); syncBuiltinESMExports(); });
  const dir = mkdtempSync(join(tmpdir(), "messages-test-only-raw-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const configBytes = readFileSync(join(path, "config.yaml"));
  writeFileSync(join(dir, "config.yaml"), configBytes);
  const config = loadConfig(dir);
  const version = "1.14.0";
  const tc = { dir, name: "anthropic/recorded/test-only-raw", provider: protocol.provider };
  await acquireOfficialCase({ tc, configBytes, protocol, model: config.model, apiKey: key,
    client: { name: "anthropic-node", version }, operation: "stream", count: 1,
    execute: invoke => invoke(messagesRequestForRecording(config), captureMessages),
  });
  assert.equal(egress.mock.callCount(), 1, "HTTPS was intercepted; this is not a live acquisition");
  assert.deepEqual(readFileSync(join(dir, "input.sse")), raw);
  assert.ok(!readdirSync(dir).includes("input.chunks.txt"));
  const replay = loadMessagesCase(tc, version);
  assert.deepEqual(replay.fixture.responses, [raw]);
  const expected = await generateMessagesExpectation(replay, version, t.signal);
  assert.deepEqual(expected.capture, replay.observedSDK);
  assert.deepEqual(readFileSync(join(dir, "input.sse")), raw);
  const metadataPath = join(dir, acquisitionMetadataFile);
  const metadata = readFileSync(metadataPath);
  const rawText = raw.toString("utf8");
  const terminal = "event: message_stop\n";
  assert.ok(rawText.includes(terminal), "test fixture must contain the original Messages terminal name");
  for (const [body, reason] of [
    [Buffer.concat([raw, Buffer.from("data: [DONE]\n\n")]), /named Messages SSE event/],
    [Buffer.from(rawText.replace(terminal, "event: message_delta\n")), /event name differs from its payload type/],
    [Buffer.from(rawText.replace(terminal, `event: \ndata: {"type":""}\n\n${terminal}`)), /named Messages SSE event/],
  ] as const) {
    writeFileSync(join(dir, "input.sse"), body);
    const receipt = JSON.parse(metadata.toString("utf8"));
    receipt.inputs["input.sse"] = digest(body);
    writeFileSync(metadataPath, JSON.stringify(receipt));
    assert.throws(() => loadMessagesCase(tc, version), reason);
  }
  writeFileSync(join(dir, "input.sse"), raw);
  writeFileSync(metadataPath, metadata);
  writeFileSync(join(dir, "input.chunks.txt"), readFileSync(join(path, "input.chunks.txt")));
  assert.throws(() => loadMessagesCase(tc, version), /cannot be combined with other replay inputs/);
});

test("test-only unary Messages relay preserves the complete imported JSON entity", async t => {
  const body = readFileSync(join(import.meta.dirname, "../anthropic/upstream/unary-text-generation/input.response.json"));
  const egress = t.mock.method(https, "request", (_options: https.RequestOptions, response: (message: Readable) => void) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) {
      response(Object.assign(Readable.from([body]), { complete: true, statusCode: 200, headers: { "content-type": "application/json" } }));
      done();
    },
  }));
  syncBuiltinESMExports();
  t.after(() => { egress.mock.restore(); syncBuiltinESMExports(); });
  const request = messagesRequestForRecording({ model: messagesRecordingModel, operation: "generate",
    system: "Use the existing dialogue.", messages: [{ role: "user", content: "A public question about the prior turn" }],
  });
  const captures: Buffer[] = [];
  const tap = await startRecordingProxy({ provider: protocol.provider, target: protocol.origin, operation: "generate",
    official: { protocol, apiKey: key, proxyToken: token, requests: [request] },
    onResponse: (_index, bytes) => captures.push(bytes), onRequest: (_index, snapshot) => assert.deepEqual(snapshot.body, request),
  });
  try {
    const capture = await captureMessages({ baseURL: `http://127.0.0.1:${tap.port}`, token, request }, t.signal);
    assert.equal(capture.completed, true);
    assert.deepEqual(capture.events, []);
    assert.deepEqual(captures, [body]);
    assert.equal(egress.mock.callCount(), 1, "intercept only, no network or acquisition artifact");
    assert.deepEqual(tap.errors, []);
  } finally {
    await tap.close();
  }
});

test("Messages acquisition blocks a sensitive invocation before calling the SDK or saving evidence", async t => {
  const egress = preventNetwork(t);
  const log = t.mock.method(console, "log", () => {});
  const dir = mkdtempSync(join(tmpdir(), "messages-acquisition-negative-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const configBytes = Buffer.from(`model: ${messagesRecordingModel}\nprompt: Say hello in a short sentence.\n`);
  writeFileSync(join(dir, "config.yaml"), configBytes);
  const request = publicRequest();
  await assert.rejects(acquireOfficialCase({ tc: { dir, name: "anthropic/recorded/negative", provider: protocol.provider },
    configBytes, protocol, model: messagesRecordingModel, apiKey: key, client: { name: "anthropic-node", version: "1.14.0" }, operation: "stream", count: 1,
    execute: invoke => invoke({ ...request, messages: [{ role: "user", content: "witness@example.invalid" }] },
      async () => assert.fail("the SDK must not receive the rejected invocation")),
  }), /sensitive-content guard/);
  assert.equal(egress.mock.callCount(), 0);
  assert.deepEqual(readdirSync(dir), ["config.yaml"]);
  assert.deepEqual(log.mock.calls.map(call => call.arguments), [["provider_http_status=unreported"]]);
});

test("Messages recording reports native HTTP 200 even if the SDK observation fails validation", async t => {
  const fixtureDir = join(import.meta.dirname, "../anthropic/recorded/simple-text");
  const fixture = loadReplayFixture({ dir: fixtureDir, name: "anthropic/recorded/simple-text", provider: protocol.provider });
  const egress = t.mock.method(https, "request", (_options: https.RequestOptions, response: (message: Readable) => void) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) {
      response(Object.assign(Readable.from([fixture.responses[0]]), { complete: true, statusCode: 200, headers: { "content-type": "text/event-stream" } }));
      done();
    },
  }));
  syncBuiltinESMExports();
  t.after(() => { egress.mock.restore(); syncBuiltinESMExports(); });
  const log = t.mock.method(console, "log", () => {});
  const dir = mkdtempSync(join(tmpdir(), "messages-invalid-sdk-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const configBytes = Buffer.from(`model: ${messagesRecordingModel}\nprompt: Say hello in a short sentence.\n`);
  writeFileSync(join(dir, "config.yaml"), configBytes);
  await assert.rejects(acquireOfficialCase({ tc: { dir, name: "anthropic/recorded/test-invalid-sdk", provider: protocol.provider },
    configBytes, protocol, model: messagesRecordingModel, apiKey: key, client: { name: "anthropic-node", version: "1.14.0" }, operation: "stream", count: 1,
    execute: invoke => invoke(publicRequest(), async (input, signal) => {
      const result = await captureMessages(input, signal);
      assert.equal(result.completed, true, "test-only SDK consumed the replay response");
      return { completed: false };
    }),
  }), /did not complete a live native exchange/);
  assert.equal(egress.mock.callCount(), 1, "the only HTTPS call was intercepted");
  assert.deepEqual(readdirSync(dir), ["config.yaml"]);
  assert.deepEqual(log.mock.calls.map(call => call.arguments), [["provider_http_status=200"]]);
});
