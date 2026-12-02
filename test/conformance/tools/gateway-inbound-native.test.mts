import assert from "node:assert/strict";
import test from "node:test";
import { parse } from "yaml";
import { jsonReply, sseReply, startNativeScript } from "./gateway-inbound-native.mts";

const legs = [{ provider: "openai", model: "gpt-4.1" }, { provider: "anthropic", model: "claude-sonnet-4-20250514" }] as const;
const key = "test-backend-key";

test("a native script preserves ordered HTTP errors and stream replies across backend legs", async () => {
  const backend = await startNativeScript({ legs, key, alias: "chat", replies: [
    jsonReply({ error: "retry" }, 0, 503),
    sseReply("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", 1),
  ] });
  try {
    const { providers } = parse(backend.catalog);
    const first = await fetch(`${providers.replay0.baseURL}/responses`, {
      method: "POST", headers: { authorization: `Bearer ${key}` }, body: JSON.stringify({ store: false }),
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
    assert.equal(backend.credentialMatched(), true);
    assert.doesNotMatch(JSON.stringify(backend.session), /test-backend-key/);
  } finally {
    await backend.close();
  }
  assert.deepEqual(backend.session.errors, []);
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
