import assert from "node:assert/strict";
import test from "node:test";
import { checkResults, scope, selectRows, selector, type Result } from "./gateway-conformance-report.mts";
import { inboundInventory } from "./gateway-inbound.mts";
import { chatTextStream } from "./gateway-inbound-scenarios.mts";
import { startReplayServer } from "./replay.mts";
import type { RequestSnapshot } from "./common.mts";

const [go, node] = inboundInventory({
  "openai-go": "go-test-pin", "openai-node": "node-test-pin",
  "anthropic-go": "go-test-pin", "anthropic-node": "node-test-pin",
});
function passed(row: Result | typeof go): Result {
  return { ...row, selector: selector(row), failedStage: null, outcome: "passed", invoked: true, errors: [] };
}

test("the exact row selector does not imply full lane or Gateway coverage", () => {
  assert.equal(scope({}), "full-gateway");
  assert.equal(scope({ lane: "inbound" }), "full-lane");
  assert.equal(scope({ id: go.id }), "filtered");
  assert.deepEqual(selectRows([go, node], { id: go.id }), [go]);
  assert.deepEqual(selectRows([go, node], { lane: "inbound", scenario: "chat-text-stream", nativeBackend: "openai-responses", client: "openai-node" }), [node]);
  assert.throws(() => selectRows([go, node], { id: "" }), /no rows matched/);
});

test("reconciliation fails closed independently of emitted result totals", () => {
  assert.deepEqual(checkResults([go, node], [passed(go), passed(node)]), []);
  assert.deepEqual(checkResults([go], [passed(go)]), []);
  assert.deepEqual(checkResults([go, node], [passed(go)]), [`missing result: ${node.id}`]);
  assert.deepEqual(checkResults([go, node], [passed(go), passed(go)]), [`duplicate result: ${go.id}`, `missing result: ${node.id}`]);
  assert.deepEqual(checkResults([go], [passed(go), passed(node)]), [`unexpected result: ${node.id}`]);
  assert.deepEqual(checkResults([go], [{ ...passed(go), invoked: false }]), [`client never invoked: ${go.id}`]);
});

const request: RequestSnapshot = {
  method: "POST", path: "/v1/responses", headers: {},
  body: { model: "gpt-4.1", stream: true, store: false, input: [{ role: "user", content: [{ type: "input_text", text: "hello" }] }] },
};
const capture = { text: "hello", choices: 1, completed: true, finishes: ["stop"], usage: [5] };

test("a successful SDK capture cannot mask a wrong native request", () => {
  chatTextStream.checkOutcome(capture);
  chatTextStream.checkRequests([request]);
  assert.throws(() => chatTextStream.checkRequests([]), /native request count/);
  assert.throws(() => chatTextStream.checkRequests([request, request]), /native request count/);
  assert.throws(() => chatTextStream.checkRequests([{ ...request, path: "/v1/chat/completions" }]), /native path/);
  assert.throws(() => chatTextStream.checkRequests([{ ...request, body: { ...request.body as object, store: true } }]), /storage flag/);
});

test("correct text cannot mask missing or duplicate terminal reasons", () => {
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, finishes: [] }), /terminal reason/);
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, finishes: ["stop", "stop"] }), /terminal reason/);
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, completed: false }), /completed iteration/);
});

test("synthetic replay checks the credential before redacting the request snapshot", async () => {
  const replay = await startReplayServer("openai");
  try {
    const session = replay.activate(go.id, chatTextStream.fixture(), headers => chatTextStream.checkHeaders(headers, "backend-test-key"));
    const bad = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer inbound-test-key" }, body: JSON.stringify(request.body),
    });
    assert.equal(bad.status, 400);
    await bad.text();
    assert.match(session.errors[0], /backend bearer credential/);
    assert.doesNotMatch(JSON.stringify(session), /(?:inbound|backend)-test-key/);
    replay.deactivate();

    const fresh = replay.activate(node.id, chatTextStream.fixture(), headers => chatTextStream.checkHeaders(headers, "backend-test-key"));
    const good = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer backend-test-key" }, body: JSON.stringify(request.body),
    });
    assert.equal(good.status, 200);
    assert.match(await good.text(), /event: response.completed/);
    assert.deepEqual(fresh.errors, []);
    chatTextStream.checkRequests(fresh.requests);
    assert.doesNotMatch(JSON.stringify(fresh), /backend-test-key/);
  } finally {
    replay.deactivate();
    await replay.close();
  }
});
