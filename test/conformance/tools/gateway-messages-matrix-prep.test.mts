import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import test, { type TestContext } from "node:test";
import { loadConfig, type Config, type RequestSnapshot } from "./common.mts";
import { captureMessages, messagesPath, messagesRequestForRecording } from "./gateway-messages-client.mts";
import { createMessagesContinuation, runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkDirectMessagesExchanges, checkMountedMessagesRequests } from "./gateway-messages-fixtures.mts";
import { loadReplayFixture, replayRequestErrors, startReplayServer } from "./replay.mts";

const root = join(import.meta.dirname, "..");

function existing(name: string) {
  return { name: `anthropic/recorded/${name}`, provider: "anthropic", dir: join(root, "anthropic", "recorded", name) };
}

function declare(name: string) {
  return loadConfig(join(root, "testdata", "inbound", "anthropic", "recorded", name));
}

type SDKCapture = Awaited<ReturnType<typeof captureMessages>>;

async function testReplay<T>(name: string, t: TestContext, run: (invoke: (request: Record<string, unknown>) => Promise<SDKCapture>) => Promise<T>) {
  const tc = existing(name);
  const replay = await startReplayServer(tc.provider);
  const session = replay.activate(`test-only ${tc.name}`, loadReplayFixture(tc));
  const token = `test-${randomUUID()}`;
  try {
    const capture = await run(request => captureMessages({ baseURL: replay.url, token, request }, t.signal));
    await replay.close();
    assert.deepEqual([...replayRequestErrors(session), ...replay.stray], []);
    return { capture, requests: session.requests };
  } finally {
    await replay.close();
  }
}

test("prepared Messages declarations distinguish unary history, output limits and native stop sequences", () => {
  const unary = messagesRequestForRecording(declare("messages-unary-history"));
  assert.equal(unary.stream, undefined);
  assert.equal(unary.max_tokens, 96);
  assert.deepEqual(unary.messages.map(message => message.role), ["user", "user", "assistant", "user"]);
  assert.equal(unary.messages[0].content, "My notebook has a blue cover.  ");
  assert.deepEqual(unary.system, [{ type: "text", text: "Answer in one short, factual sentence." }]);
  const length = messagesRequestForRecording(declare("messages-max-tokens"));
  assert.equal(length.stream, true);
  assert.equal(length.max_tokens, 8);
  const stop = messagesRequestForRecording(declare("messages-stop-sequence"));
  assert.equal(stop.stream, undefined);
  assert.deepEqual(stop.stop_sequences, ["END_BOOKMARK"]);
  for (const name of ["messages-parallel-results", "messages-dependent-tool-turns", "messages-tool-error-recovery"]) {
    const request = messagesRequestForRecording(declare(name));
    assert.equal(request.stream, true);
    assert.ok(request.tools?.length);
  }
});

test("test-only official text replay cannot qualify an unobserved finish or a spurious SDK completion", async t => {
  const config = loadConfig(existing("simple-text").dir);
  const literal = JSON.parse(readFileSync(join(existing("simple-text").dir, "expected-requests.jsonl"), "utf8")).body;
  const { capture } = await testReplay("simple-text", t, invoke => invoke(literal));
  checkDirectMessagesExchanges(config, capture);
  const changed = (stopReason: "max_tokens" | "stop_sequence"): Config => ({ ...config,
    providerOptions: { "anthropic-messages": { stopReason, ...(stopReason === "stop_sequence" ? { stop_sequences: ["END_BOOKMARK"] } : {}) } },
  });
  assert.throws(() => checkDirectMessagesExchanges(changed("max_tokens"), capture), /terminal stop reason was not observed/);
  assert.throws(() => checkDirectMessagesExchanges(changed("stop_sequence"), capture), /terminal stop reason was not observed/);
  const incomplete = { ...capture, events: capture.events.filter(event => event.type !== "message_delta"), completed: true };
  assert.throws(() => checkDirectMessagesExchanges(config, incomplete), /missing Messages terminal delta/);
});

test("test-only genuine parallel capture reverses actual result IDs and rejects missing or partial calls", async t => {
  const config: Config = { ...loadConfig(existing("parallel-tool-calls").dir), model: declare("messages-parallel-results").model,
    providerOptions: { "anthropic-messages": { toolTurns: [{ calls: ["get_weather", "get_weather"], resultOrder: "reverse" }] } },
  };
  const first = messagesRequestForRecording(config);
  const { capture, requests } = await testReplay("parallel-tool-calls", t, invoke => runMessagesExchanges(config, first, invoke));
  assert.ok(Array.isArray(capture) && capture.length === 2);
  const turn = capture[0] as SDKCapture;
  const calls = turn.message?.content.filter(block => block.type === "tool_use");
  assert.ok(calls?.length === 2 && calls.every(block => "id" in block));
  const [a, b] = calls.map(block => "id" in block ? block.id : undefined);
  assert.ok(a && b && a !== b);
  const next = requests[1].body as { messages: { content: { tool_use_id: string }[] }[] };
  assert.deepEqual(next.messages.at(-1)?.content.map(result => result.tool_use_id), [b, a]);
  const promised: RequestSnapshot[] = requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
  assert.deepEqual(checkMountedMessagesRequests(promised, promised), []);
  const broken = structuredClone(promised);
  (broken[1].body as typeof next).messages.at(-1)!.content[0].tool_use_id = a;
  assert.throws(() => checkMountedMessagesRequests(broken, promised), /native request differs/);

  const mutate = (change: (capture: SDKCapture) => void) => {
    const invalid = structuredClone(turn);
    change(invalid);
    return () => createMessagesContinuation(config)(first, invalid, true);
  };
  assert.throws(mutate(invalid => {
    const blocks = invalid.message!.content;
    const missing = blocks.length - 1;
    blocks.pop();
    invalid.events = invalid.events.filter(event => !("index" in event) || event.index !== missing);
  }), /did not observe the declared calls/);
  assert.throws(mutate(invalid => {
    const block = invalid.message!.content.find(block => block.type === "tool_use");
    assert.ok(block && "id" in block);
    Reflect.deleteProperty(block, "id");
  }));
});

test("test-only genuine dependent capture requires the preceding result field, not a guessed value", async t => {
  const config: Config = { ...loadConfig(existing("multi-tool-chain").dir), model: declare("messages-dependent-tool-turns").model,
    providerOptions: { "anthropic-messages": { toolTurns: [{ calls: ["lookup_data"] },
      { calls: ["convert_number"], readsPrevious: { tool: "lookup_data", field: "value", argument: "value" } },
      { calls: ["format_report"] }] } },
  };
  const first = messagesRequestForRecording(config);
  const { capture } = await testReplay("multi-tool-chain", t, invoke => runMessagesExchanges(config, first, invoke));
  assert.ok(Array.isArray(capture) && capture.length === 4);

  const incomplete = structuredClone(capture[1]) as SDKCapture;
  const last = incomplete.events.findLast(event => "inputJSONDelta" in event && event.inputJSONDelta?.endsWith("}"));
  assert.ok(last && "inputJSONDelta" in last && last.inputJSONDelta !== undefined);
  last.inputJSONDelta = last.inputJSONDelta.slice(0, -1);
  const incompleteNext = createMessagesContinuation(config);
  const afterFirst = incompleteNext(first, capture[0], false);
  assert.throws(() => incompleteNext(afterFirst, incomplete, false), /tool input fragments do not form complete JSON/);

  const changed = structuredClone(capture[1]) as SDKCapture;
  const call = changed.message?.content.find(block => block.type === "tool_use");
  assert.ok(call && "input" in call && call.input && typeof call.input === "object");
  Object.assign(call.input, { value: 0 });
  const fragments = changed.events.filter(event => "inputJSONDelta" in event);
  assert.ok(fragments.length);
  for (const fragment of fragments) fragment.inputJSONDelta = "";
  fragments[fragments.length - 1].inputJSONDelta = JSON.stringify(call.input);
  const next = createMessagesContinuation(config);
  const second = next(first, capture[0], false);
  assert.throws(() => next(second, changed, false), /dependent Messages tool argument differs/);
});

test("test-only genuine tool capture attaches an error, but an early text reply does not prove recovery", async t => {
  const existingCase = existing("tool-call");
  const original = loadConfig(existingCase.dir);
  const direct = messagesRequestForRecording({ ...original, model: declare("messages-tool-error-recovery").model });
  const { capture } = await testReplay("tool-call", t,
    invoke => runMessagesExchanges(original, direct, invoke));
  assert.ok(Array.isArray(capture) && capture.length === 2);
  const config: Config = { ...original, model: declare("messages-tool-error-recovery").model, stopWhenStepCount: 3,
    tools: { get_weather: { ...original.tools!.get_weather, mockError: "Public test tool is temporarily unavailable." } },
    providerOptions: { "anthropic-messages": { stopReason: "end_turn", toolTurns: [{ calls: ["get_weather"] }, { calls: ["get_weather"] }] } },
  };
  const next = createMessagesContinuation(config);
  const first = messagesRequestForRecording(config);
  const second = next(first, capture[0], false);
  const prior = (capture[0] as SDKCapture).message?.content.find(block => block.type === "tool_use");
  assert.ok(prior && "id" in prior);
  assert.deepEqual(second.messages.at(-1), { role: "user", content: [{ type: "tool_result", tool_use_id: prior.id,
    is_error: true, content: [{ type: "text", text: config.tools!.get_weather.mockError }] }] });
  let turns = 0;
  await assert.rejects(runMessagesExchanges(config, first, async () => {
    assert.ok(turns < 2, "a premature final reply must not trigger a third SDK request");
    return capture[turns++];
  }), /tool_use/);
  assert.equal(turns, 2);
});