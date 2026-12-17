import assert from "node:assert/strict";
import test from "node:test";
import { sdkResultDifferences } from "./gateway-sdk-result.mts";

const direct = {
  sdk: {
    result: { id: "msg_1", content: [{ type: "thinking", thinking: "reason", signature: "native" }] },
    events: [
      { type: "content_block_delta", index: 0, delta: { type: "signature_delta", signature: "native" } },
      { type: "content_block_stop", index: 0 },
    ],
  },
};

test("full SDK comparison keeps unknown fields, nested fields, and event order", () => {
  const mounted = structuredClone(direct);
  const compare = () => sdkResultDifferences(mounted, direct, "messages");
  assert.deepEqual(compare(), []);
  mounted.sdk.result.content[0].signature = "changed";
  Object.assign(mounted.sdk.events[1], { extra: null });
  assert.deepEqual(compare(), [
    'exchanges[0].result.content[0].signature: observed "changed"; expected "native"',
    "exchanges[0].events[1].extra: observed null; expected (missing)",
  ]);
  mounted.sdk.events.reverse();
  assert.ok(compare().some(error => error.includes("events[0].type")));
  mounted.sdk.events.pop();
  assert.ok(compare().some(error => error.includes("events.length: observed 1; expected 2")));
});

test("Chat compares whole tool arguments across a split opening and fragment boundaries", () => {
  const event = (delta: object) => ({ id: "chat_1", choices: [{ index: 0, delta, finish_reason: null, logprobs: null }], usage: null });
  const start = (args: string) => ({ index: 0, id: "call_1", type: "function", function: { name: "lookup", arguments: args } });
  const args = (fragment: string) => event({ tool_calls: [{ index: 0, function: { arguments: fragment } }] });
  const reference = { sdk: {
    result: { usage: { completion_tokens_details: { audio_tokens: 0, reasoning_tokens: 2 } } },
    events: [event({ role: "assistant", content: null, refusal: null, tool_calls: [start('{"item":')] }), args('"toy"}')],
  } };
  const mounted = { sdk: {
    result: { usage: { completion_tokens_details: { reasoning_tokens: 2 } } },
    events: [event({ role: "assistant" }), event({ tool_calls: [start("")] }), args('{"item":"toy"}')],
  } };
  const compare = () => sdkResultDifferences(mounted, reference, "chat");
  assert.deepEqual(compare(), []);
  mounted.sdk.events[2] = args('{"item":"train"}');
  assert.ok(compare().some(error => error.includes("function.arguments")));
  reference.sdk.result.usage.completion_tokens_details.audio_tokens = 1;
  assert.ok(compare().some(error => error.includes("audio_tokens: observed (missing); expected 1")));
});

test("Messages allows an empty tool delta only if it carries no other data", () => {
  const event = (partial_json: string) => ({ type: "content_block_delta", index: 0, delta: { type: "input_json_delta", partial_json } });
  const mounted = { sdk: { result: {}, events: [event('{"item":"toy"}')] } };
  const empty = event("");
  const reference = { sdk: { result: {}, events: [empty, event('{"item":'), event('"toy"}')] } };
  assert.deepEqual(sdkResultDifferences(mounted, reference, "messages"), []);
  Object.assign(empty.delta, { extra: 1 });
  assert.ok(sdkResultDifferences(mounted, reference, "messages").length);
});

test("legacy SDK projection does not count as full comparison evidence", () => {
  assert.throws(() => sdkResultDifferences({ completed: true }, direct, "messages"));
});
