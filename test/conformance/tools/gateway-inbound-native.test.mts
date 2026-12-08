import assert from "node:assert/strict";
import { request } from "node:http";
import { once } from "node:events";
import test from "node:test";
import { parse } from "yaml";
import { jsonReply, sseReply, startNativeScript } from "./gateway-inbound-native.mts";
import { checkInboundRequests, inboundInventory } from "./gateway-inbound.mts";
import { replayRequestErrors, startReplayServer, type ReplaySession } from "./replay.mts";

const legs = [{ provider: "openai", model: "gpt-4.1" }, { provider: "anthropic", model: "claude-sonnet-4-20250514" }] as const;
const key = "test-backend-key";

test("a native script preserves ordered HTTP errors and stream replies across backend legs", async () => {
  const backend = await startNativeScript({ legs, key, alias: "chat", replies: [
    jsonReply({ error: "retry" }, 0, 503),
    sseReply("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", 1),
  ] });
  try {
    const { providers } = parse(backend.catalog);
    const bodyJSON = '{\n  "store": false\n}\n';
    const first = await fetch(`${providers.replay0.baseURL}/responses`, {
      method: "POST", headers: { authorization: `Bearer ${key}` }, body: bodyJSON,
    });
    assert.equal(first.status, 503);
    assert.deepEqual(await first.json(), { error: "retry" });
    const second = await fetch(`${providers.replay1.baseURL}/v1/messages`, {
      method: "POST", headers: { "x-api-key": key }, body: JSON.stringify({ stream: true }),
    });
    assert.equal(second.status, 200);
    assert.equal(second.headers.get("content-type"), "text/event-stream");
    assert.match(await second.text(), /message_stop/);
    assert.deepEqual(backend.session.requests.map(request => request.path), ["/v1/responses", "/v1/messages"]);
    assert.equal(backend.session.requestCount, 2);
    assert.equal(backend.session.requests[0].bodyJSON, bodyJSON);
    assert.equal(backend.credentialMatched(), true);
    assert.doesNotMatch(JSON.stringify(backend.session), /test-backend-key/);
  } finally {
    await backend.close();
  }
  assert.deepEqual(backend.session.errors, []);
});

test("a native script uses request arrival order even when the first body finishes last", { timeout: 5_000 }, async () => {
  const backend = await startNativeScript({ legs, key, alias: "chat", replies: [jsonReply({}, 0, 503), jsonReply({}, 1)] });
  try {
    const { providers } = parse(backend.catalog);
    const held = request(`${providers.replay1.baseURL}/v1/messages`, { method: "POST",
      headers: { "x-api-key": key, expect: "100-continue", "content-length": "2" } });
    const ready = once(held, "continue");
    const response = once(held, "response");
    held.flushHeaders();
    await ready;
    const next = await fetch(`${providers.replay0.baseURL}/responses`, {
      method: "POST", headers: { authorization: `Bearer ${key}` }, body: "{}",
    });
    await next.text();
    held.end("{}");
    const [first] = await response;
    first.resume();
    await once(first, "end");
    assert.equal(next.status, 400);
    assert.equal(first.statusCode, 400);
    assert.deepEqual(backend.session.requests.map(entry => entry.path), ["/v1/messages", "/v1/responses"]);
    assert.deepEqual(backend.session.errors.map(error => error.match(/native backend on attempt \d/)?.[0]).sort(),
      ["native backend on attempt 1", "native backend on attempt 2"]);
  } finally {
    await backend.close();
  }
});

test("an incomplete scripted attempt fails even when the row expects no native requests", { timeout: 5_000 }, async () => {
  const rows = inboundInventory({ "openai-go": "test-go", "openai-node": "test-node" });
  const row = rows.find(row => row.id === "inbound/chat-multiple-choices-refused/openai-responses/openai-node");
  assert.ok(row?.contract.prepareBackend);
  const backend = await row.contract.prepareBackend(key);
  try {
    const { providers } = parse(backend.catalog);
    const held = request(`${providers.replay0.baseURL}/responses`, { method: "POST",
      headers: { authorization: `Bearer ${key}`, expect: "100-continue", "content-length": "2" } });
    const ready = once(held, "continue");
    held.flushHeaders();
    await ready;
    const closed = new Promise<void>(resolve => held.once("close", resolve));
    held.on("error", () => {});
    held.destroy();
    await closed;
  } finally {
    await backend.close();
  }
  assert.equal(backend.session.requestCount, 1);
  assert.deepEqual(backend.session.requests, []);
  assert.equal(backend.credentialMatched(), false);
  assert.throws(() => checkInboundRequests(row.contract, backend.session), /captured 0 of 1 native requests/);
});

test("scripted and fixture backends count malformed UTF-8 arrivals without capturing them", async t => {
  const body = new Uint8Array([...Buffer.from('{"value":"'), 0xff, ...Buffer.from('"}')]);
  const options = { method: "POST", headers: { authorization: `Bearer ${key}` }, body };
  async function check(url: string, session: ReplaySession, close: () => Promise<void>) {
    try {
      const response = await fetch(url, options);
      assert.equal(response.status, 400);
      await response.text();
    } finally {
      await close();
    }
    assert.equal(session.requestCount, 1);
    assert.deepEqual(session.requests, []);
    assert.match(replayRequestErrors(session).join("\n"), /captured 0 of 1 native requests[\s\S]*not valid for encoding utf-8/i);
  }
  await t.test("scripted", async () => {
    const prepared = await startNativeScript({ legs: [{ provider: "openai", model: "gpt-4.1" }], key, alias: "chat", replies: [] });
    const { providers } = parse(prepared.catalog);
    await check(providers.replay0.baseURL + "/responses", prepared.session, prepared.close);
  });
  await t.test("fixture", async () => {
    const replay = await startReplayServer("openai");
    const session = replay.activate("invalid-utf8", { responses: [], unary: true });
    await check(replay.url + "/v1/responses", session, async () => { replay.deactivate(); await replay.close(); });
  });
});

test("a native script refuses the wrong backend or credential and reports missing replies", async () => {
  const backend = await startNativeScript({ legs, key, alias: "chat", replies: [jsonReply({}), jsonReply({}, 1)] });
  try {
    const { providers } = parse(backend.catalog);
    for (const [path, headers] of [
      [`${providers.replay1.baseURL}/v1/messages`, { "x-api-key": key }],
      [`${providers.replay0.baseURL}/responses`, { authorization: "Bearer test-inbound-token" }],
    ] as const) {
      const response = await fetch(path, { method: "POST", headers, body: "{}" });
      assert.equal(response.status, 400);
      await response.text();
    }
    assert.equal(backend.credentialMatched(), false);
    assert.doesNotMatch(JSON.stringify(backend.session), /test-backend-key|test-inbound-token/);
  } finally {
    await backend.close();
  }
  assert.match(backend.session.errors[0], /native backend on attempt 1/);
  assert.match(backend.session.errors[1], /native credential role on attempt 2/);
  assert.match(backend.session.errors[2], /served 0 of 2/);
});
