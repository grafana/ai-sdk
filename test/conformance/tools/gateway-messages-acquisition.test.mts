import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import https from "node:https";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable, Writable } from "node:stream";
import test, { type TestContext } from "node:test";
import type { RequestSnapshot } from "./common.mts";
import { captureMessages, messagesAPIVersion, messagesPath, messagesRecordingModel,
  messagesRequestForRecording } from "./gateway-messages-client.mts";
import { anthropicMessages as protocol } from "./official-profile.mts";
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

test("official Messages materialized sensitive content and wrong API version are blocked before HTTPS", async t => {
  const egress = preventNetwork(t);
  const request = publicRequest();
  const base = (port: number) => `http://127.0.0.1:${port}${messagesPath}`;
  const admitted = () => assert.fail("rejected request must not produce a snapshot");
  await assert.rejects(proxy([{ ...request, messages: [{ role: "user", content: key }] }], admitted), /sensitive-content guard/);
  for (const change of ["sensitive tool result", "wrong API version"] as const) {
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

test("Messages admission does not dial HTTPS for a sensitive second turn after an approved first turn", async t => {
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
