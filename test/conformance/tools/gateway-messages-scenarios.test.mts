import assert from "node:assert/strict";
import test from "node:test";
import type { RequestSnapshot } from "./common.mts";
import { checkChatInventory, checkMessagesInventory, inboundInventory } from "./gateway-inbound.mts";
import { checkMessagesErrorTrace, messagesContinuation } from "./gateway-messages-scenarios.mts";
import { fixtureResponse } from "./replay.mts";

const pins = { "openai-go": "existing", "openai-node": "existing", "anthropic-go": "v2.15.0", "anthropic-node": "1.14.0" };

test("each Messages scenario registers both exact client versions, without replacing Chat", () => {
  const rows = inboundInventory(pins);
  assert.equal(new Set(rows.map(row => row.id)).size, rows.length);
  assert.deepEqual(checkChatInventory(rows), []);
  assert.deepEqual(checkMessagesInventory(rows), []);
  const messages = rows.filter(row => row.inboundAPI === "anthropic-messages");
  assert.equal(messages.length, 16);
  for (const row of messages) assert.equal(row.clientVersion, pins[row.driver]);
  assert.equal(messages.filter(row => row.source === "recorded").length, 2);
  assert.equal(messages.filter(row => row.source === "upstream").length, 2);
});

const user = { role: "user", content: [{ type: "text", text: "hello" }] };
const ids = ["toolu_a", "toolu_b"];
const assistant = { role: "assistant", content: ids.map((id, i) => ({ type: "tool_use", id, name: "lookup", input: { city: ["Oslo", "Lima"][i] } })) };
const results = { role: "user", content: ids.map(id => ({ type: "tool_result", tool_use_id: id, content: [{ type: "text", text: `result for ${id}` }] })) };

function nativeRequest(messages: object[]): RequestSnapshot {
  return { method: "POST", path: "/v1/messages", headers: {}, body: { model: "claude-sonnet-4-5-20250929", stream: true, max_tokens: 128,
    tools: [{
      name: "lookup", eager_input_streaming: true,
      input_schema: { type: "object", properties: { city: { type: "string" } }, required: ["city"] },
    }], messages } };
}

test("successful tool continuation cannot hide a mismatched native result ID", () => {
  const requests = [nativeRequest([user]), nativeRequest([user, assistant, results])];
  messagesContinuation.checkRequests(requests);
  const corrupt = structuredClone(results);
  corrupt.content[0].tool_use_id = ids[1];
  assert.throws(() => messagesContinuation.checkRequests([requests[0], nativeRequest([user, assistant, corrupt])]), /correlated results/);
});

test("the trace oracle observes frames that follow the SDK's error", () => {
  const frames = ["message_start", "content_block_start", "content_block_delta", "content_block_stop"].map(type => ({ type }));
  const error = { type: "error", error: { type: "overloaded_error", message: "service unavailable" } };
  const encode = (sequence: object[]) => fixtureResponse(sequence.map(frame => JSON.stringify(frame)).join("\n"), "anthropic").toString();
  checkMessagesErrorTrace(encode([...frames, error]));
  assert.throws(() => checkMessagesErrorTrace(encode([...frames, error, { type: "message_stop" }])), /no successful terminal/);
  assert.throws(() => checkMessagesErrorTrace(encode([...frames, error, error])), /one error/);
  assert.throws(() => checkMessagesErrorTrace(encode([...frames, { ...error, error: { ...error.error, message: "synthetic-upstream-error-detail" } }])), /upstream detail leaked/);
});
