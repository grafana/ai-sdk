import assert from "node:assert/strict";
import test from "node:test";
import { compareSDKResults } from "./gateway-sdk-result.mts";

function sdkResultDifferences(observed: unknown, expected: unknown, api: "chat" | "messages") {
  return compareSDKResults(observed, expected, api).differences;
}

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

test("customer Chat metadata omissions are pinned without permitting operator disclosure", () => {
  const observed = { completed: true, sdk: { result: { id: "chat_1" }, events: [] } };
  const expected = { completed: true, sdk: { result: { id: "chat_1", service_tier: "default", system_fingerprint: "fp_1" }, events: [] } };
  assert.deepEqual(compareSDKResults(observed, expected, "chat"), { differences: [], expectedFailures: [] });
  const customer = compareSDKResults(observed, expected, "chat", false, "customer-key");
  assert.deepEqual(customer.differences, []);
  assert.deepEqual(customer.expectedFailures.map(failure => failure.issue), [1341, 1341]);
  const unexpectedPass = compareSDKResults(expected, expected, "chat", false, "customer-key");
  assert.equal(unexpectedPass.differences.length, 2);
  assert.ok(unexpectedPass.differences.every(diff => diff.includes("did not reproduce")));
  assert.equal(compareSDKResults(expected, expected, "chat").differences.length, 2);
  const wrong = structuredClone(expected);
  wrong.sdk.result.service_tier = "flex";
  assert.ok(compareSDKResults(wrong, expected, "chat", false, "customer-key").differences.some(diff => diff.includes('observed "flex"')));
});

test("Go normalizes absent accumulator metadata without masking raw Chat chunks", () => {
  const capture = { completed: true, sdk: { result: { service_tier: "", system_fingerprint: "" }, events: [{ choices: [] }] } };
  for (const catalog of ["operator", "customer-key"] as const) {
    assert.deepEqual(compareSDKResults(capture, capture, "chat", true, catalog), { differences: [], expectedFailures: [] });
  }
  const mounted = structuredClone(capture);
  Object.assign(mounted.sdk.events[0], { service_tier: "" });
  assert.match(compareSDKResults(mounted, capture, "chat", true).differences[0], /events\[0\]\.service_tier/);
});

test("Messages pins catalog-dependent metadata and distinguishes null from non-null stop details", () => {
  const nativeUsage = { inference_geo: "us", speed: "standard", service_tier: "standard" };
  const reference = { completed: true, sdk: {
    result: { model: "claude-haiku", usage: nativeUsage, stop_details: null },
    events: [{ type: "message_start", message: { model: "claude-haiku", usage: { ...nativeUsage, output_tokens: 3 } } }],
  } };
  const observed = { completed: true, sdk: {
    result: { model: "public/conformance", usage: {} },
    events: [{ type: "message_start", message: { model: "public/conformance", usage: { output_tokens: 0 } } }],
  } };
  const operator = compareSDKResults(observed, reference, "messages");
  assert.deepEqual(operator.differences, []);
  assert.deepEqual(operator.expectedFailures.map(failure => failure.issue).sort(), [1336, 1342]);
  const customer = compareSDKResults(observed, reference, "messages", false, "customer-key");
  assert.deepEqual(customer.differences, []);
  assert.equal(customer.expectedFailures.filter(failure => failure.issue === 1336).length, 7);
  assert.equal(customer.expectedFailures.filter(failure => failure.issue === 1343).length, 2);
  const nonnull = structuredClone(reference);
  Object.assign(nonnull.sdk.result, { stop_details: { type: "refusal", explanation: "Public explanation" } });
  assert.match(compareSDKResults(observed, nonnull, "messages").differences[0], /stop_details/);
});

test("Messages pins do not cover unrelated event types or literal dotted fields", () => {
  const expected = { completed: true, sdk: {
    result: { "usage.speed": "standard" },
    events: [{ type: "message_stop", message: { usage: { output_tokens: 3 } } },
      { type: "message_delta", usage: { speed: "standard" } }],
  } };
  const mounted = { completed: true, sdk: {
    result: {},
    events: [{ type: "message_stop", message: { usage: { output_tokens: 0 } } }, { type: "message_delta", usage: {} }],
  } };
  const comparison = compareSDKResults(mounted, expected, "messages", false, "customer-key");
  assert.deepEqual(comparison.expectedFailures, []);
  assert.equal(comparison.differences.length, 3);
  assert.match(comparison.differences[0], /result\["usage\.speed"\]/);
});

test("opaque Messages data is withheld for both catalog modes", () => {
  const native = { completed: true, sdk: { result: { container: { id: "container-probe" }, diagnostics: { note: "opaque" } }, events: [] } };
  const mounted = { completed: true, sdk: { result: {}, events: [] } };
  for (const catalog of ["operator", "customer-key"] as const) {
    assert.deepEqual(compareSDKResults(mounted, native, "messages", false, catalog), { differences: [], expectedFailures: [] });
    assert.equal(compareSDKResults(native, native, "messages", false, catalog).differences.length, 2);
  }
});

test("a failed SDK turn or legacy projection cannot serve as full comparison evidence", () => {
  assert.throws(() => sdkResultDifferences({ completed: true }, direct, "messages"));
  assert.throws(() => sdkResultDifferences(direct, { ...direct, completed: false, error: {} }, "messages"));
});
