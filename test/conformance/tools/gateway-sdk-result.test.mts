import assert from "node:assert/strict";
import test from "node:test";
import { sdkResultDifferences } from "./gateway-sdk-result.mts";

const direct = {
  completed: true,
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
  const reference = { completed: true, sdk: {
    result: { usage: { completion_tokens_details: { audio_tokens: 0, reasoning_tokens: 2 } } },
    events: [event({ role: "assistant", content: null, refusal: null, tool_calls: [start('{"item":')] }), args('"toy"}')],
  } };
  const mounted = { completed: true, sdk: {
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
  const mounted = { completed: true, sdk: { result: {}, events: [event('{"item":"toy"}')] } };
  const empty = event("");
  const reference = { completed: true, sdk: { result: {}, events: [empty, event('{"item":'), event('"toy"}')] } };
  assert.deepEqual(sdkResultDifferences(mounted, reference, "messages"), []);
  Object.assign(empty.delta, { extra: 1 });
  assert.ok(sdkResultDifferences(mounted, reference, "messages").length);
});

test("Chat keeps logprobs on content when splitting the opening role", () => {
  const logprobs = { content: [{ token: "hello", logprob: -0.1 }], refusal: null };
  const event = (delta: object, logprobs: object | null) => ({ choices: [{ index: 0, delta, finish_reason: null, logprobs }] });
  const capture = (events: object[]) => ({ completed: true, sdk: { result: {}, events } });
  const reference = capture([event({ role: "assistant", content: "hello" }, logprobs)]);
  const mounted = capture([event({ role: "assistant" }, null), event({ content: "hello" }, logprobs)]);
  assert.deepEqual(sdkResultDifferences(mounted, reference, "chat"), []);
});

test("Chat preserves parallel tool order across grouped and separate argument chunks", () => {
  const tool = (index: number, args: string) => ({ index, function: { arguments: args } });
  const event = (...tool_calls: ReturnType<typeof tool>[]) => ({ choices: [{ index: 0, delta: { tool_calls }, finish_reason: null }] });
  const capture = (events: object[]) => ({ completed: true, sdk: { result: {}, events } });
  const args = [tool(0, '{"first":1}'), tool(1, '{"second":2}')];
  const mounted = capture(args.map(arg => event(arg)));
  assert.deepEqual(sdkResultDifferences(mounted, capture([event(...args)]), "chat"), []);
  assert.ok(sdkResultDifferences(mounted, capture([event(...args.reverse())]), "chat").length);

  const continuation = tool(0, '1}');
  const start = { ...tool(1, ""), id: "call_2", type: "function", function: { name: "lookup", arguments: "" } };
  const grouped = capture([event(continuation, start)]);
  const separated = capture([event(continuation), event(start)]);
  assert.ok(sdkResultDifferences(grouped, separated, "chat").length);
});

test("approved omissions do not hide mounted additions or repeated unknown metadata", () => {
  const chatReference = { completed: true, sdk: { result: { service_tier: "default" }, events: [] } };
  const chatMounted = { completed: true, sdk: { result: {}, events: [] } };
  assert.deepEqual(sdkResultDifferences(chatMounted, chatReference, "chat"), []);
  Object.assign(chatMounted.sdk.result, { service_tier: "priority" });
  assert.ok(sdkResultDifferences(chatMounted, chatReference, "chat").some(diff => diff.includes("service_tier")));

  const first = { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "a", diagnostics: null } };
  const messagesReference = { completed: true, sdk: { result: {}, events: [first] } };
  const messagesMounted = structuredClone(messagesReference);
  messagesMounted.sdk.events.push({ ...first, delta: { ...first.delta, text: "" } });
  assert.ok(sdkResultDifferences(messagesMounted, messagesReference, "messages").length);
});

test("a failed SDK turn or legacy projection cannot serve as full comparison evidence", () => {
  assert.throws(() => sdkResultDifferences({ completed: true }, direct, "messages"));
  assert.throws(() => sdkResultDifferences(direct, { ...direct, completed: false, error: {} }, "messages"));
});
