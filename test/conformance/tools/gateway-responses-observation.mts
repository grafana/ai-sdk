import assert from "node:assert/strict";
import type { Response, ResponseOutputItem, ResponseStreamEvent } from "openai/resources/responses/responses";

export type ResponsesDriver = "openai-go" | "openai-node";
export type ResponsesLeg = "direct" | "mounted";

type DeltaEvent = Extract<ResponseStreamEvent, {
  type: "response.output_text.delta" | "response.function_call_arguments.delta" | "response.reasoning_summary_text.delta";
}>;
type SupportedItem = Extract<ResponseOutputItem, { type: "message" | "function_call" | "reasoning" }>;

export interface ResponsesCapture {
  events: ResponseStreamEvent[];
  wire?: ResponseStreamEvent[];
  interim: { type: DeltaEvent["type"]; sequence: number; outputIndex: number; itemID: string; partIndex?: number; value: string }[];
  final: Response;
  text: string;
  calls: { call_id: string; name: string; arguments: string }[];
}

function usage(response: Response) {
  const u = response.usage;
  assert.ok(u, "terminal usage missing");
  const values = [u.input_tokens, u.output_tokens, u.total_tokens, u.input_tokens_details.cached_tokens,
    u.input_tokens_details.cache_write_tokens, u.output_tokens_details.reasoning_tokens];
  assert.ok(values.every(n => Number.isSafeInteger(n) && n >= 0), "invalid terminal usage");
  assert.ok(u.input_tokens > 0 && u.output_tokens > 0);
  assert.equal(u.total_tokens, u.input_tokens + u.output_tokens);
  return values;
}

function supportedItem(item: ResponseOutputItem, leg: ResponsesLeg): asserts item is SupportedItem {
  assert.ok(item.type === "message" || item.type === "function_call" || item.type === "reasoning", `unsupported recorded item: ${item.type}`);
  if (item.type === "reasoning" && leg === "mounted") {
    assert.ok(item.encrypted_content == null || /^(gwr1\.[A-Za-z0-9_-]+|<redacted>)$/.test(item.encrypted_content), "mounted output leaked encrypted reasoning");
  }
}

function completedItem(item: ResponseOutputItem, leg: ResponsesLeg) {
  supportedItem(item, leg);
  if (item.type !== "reasoning" || item.status !== undefined) assert.equal(item.status, "completed", "output item must be completed");
  switch (item.type) {
    case "message": {
      assert.equal(item.role, "assistant");
      assert.equal(item.content.length, 1);
      const part = item.content[0];
      assert.equal(part.type, "output_text");
      assert.deepEqual(part.annotations, [], "expected empty output text annotations");
      return { type: item.type, value: part.text } as const;
    }
    case "function_call": {
      assert.ok(item.call_id && item.name);
      const args: unknown = JSON.parse(item.arguments);
      assert.ok(args && typeof args === "object" && !Array.isArray(args), "function arguments must be an object");
      return { type: item.type, call_id: item.call_id, name: item.name, arguments: item.arguments } as const;
    }
    case "reasoning":
      return { type: item.type, summaries: item.summary.map(part => {
        assert.equal(part.type, "summary_text");
        return part.text;
      }) } as const;
  }
}

export function recordedResponsesOutcome(response: Response, leg: ResponsesLeg) {
  assert.equal(response.status, "completed");
  assert.equal(response.error, null, "completed response contains an error");
  assert.equal(response.incomplete_details, null, "completed response contains an incomplete reason");
  assert.ok(Array.isArray(response.output) && response.output.length > 0, "completed response is missing the recorded item");
  return { outcomes: response.output.map(item => completedItem(item, leg)), usage: usage(response) };
}

type Outcome = ReturnType<typeof completedItem>;
type Part = { value: string; phase: "open" | "text-done" | "part-done" };
type Item = { added: SupportedItem; parts: Part[]; args: string; argsDone: boolean; done?: Outcome };

export function observeResponses(capture: ResponsesCapture, driver: ResponsesDriver, leg: ResponsesLeg) {
  const observed = observeTurn(capture, capture.events, driver, leg);
  if (driver === "openai-node") {
    assert.ok(capture.wire, "missing raw Node Responses frames");
    assert.deepEqual(observeTurn(capture, capture.wire, driver, leg), observed, "SDK observation differs from the raw wire");
  }
  return observed;
}

function outputPartIndex(event: ResponseStreamEvent) {
  return "content_index" in event ? event.content_index : "summary_index" in event ? event.summary_index : undefined;
}

export function recordedResponsesTrace(events: ResponseStreamEvent[]) {
  assert.equal(events[0]?.type, "response.created");
  assert.equal(events[1]?.type, "response.in_progress");
  assert.equal(events.at(-1)?.type, "response.completed");
  return events.slice(2, -1).map(event => {
    assert.ok("output_index" in event, "expected an output event");
    return { type: event.type, outputIndex: event.output_index, partIndex: outputPartIndex(event), delta: "delta" in event ? event.delta : undefined };
  });
}

function observeTurn(capture: ResponsesCapture, events: ResponseStreamEvent[], driver: ResponsesDriver, leg: ResponsesLeg) {
  const { interim, final } = capture;
  const [created, inProgress] = events;
  const terminal = events.at(-1);
  assert.equal(created?.type, "response.created");
  assert.equal(inProgress?.type, "response.in_progress");
  assert.equal(terminal?.type, "response.completed");
  assert.ok(created.response.id.startsWith("resp_"));
  for (const { response } of [created, inProgress]) {
    assert.equal(response.id, created.response.id);
    assert.equal(response.model, created.response.model);
    assert.equal(response.status, "in_progress");
    assert.deepEqual(response.output, []);
  }
  assert.deepEqual(events.map(event => event.sequence_number), events.map((_, i) => i), "event sequence is not contiguous");
  const items: Item[] = [];
  const ids = new Set<string>();
  const callIDs = new Set<string>();
  const expectedInterim: ResponsesCapture["interim"] = [];
  function delta(event: DeltaEvent, value: string) {
    assert.ok(event.delta.length, "empty interim delta");
    const partIndex = outputPartIndex(event);
    expectedInterim.push({
      type: event.type, sequence: event.sequence_number, outputIndex: event.output_index, itemID: event.item_id,
      ...(partIndex !== undefined && { partIndex }), value,
    });
  }
  for (const event of events.slice(2, -1)) {
    assert.ok("output_index" in event, `unexpected event: ${event.type}`);
    const index = event.output_index;
    if (event.type === "response.output_item.added") {
      const { item } = event;
      supportedItem(item, leg);
      assert.equal(index, items.length, "output items added out of order");
      assert.ok(item.id && item.id.startsWith({ message: "msg_", function_call: "fc_", reasoning: "rs_" }[item.type]));
      assert.ok(!ids.has(item.id), "reused output item ID");
      ids.add(item.id);
      if (item.type !== "reasoning" || item.status !== undefined) assert.equal(item.status, "in_progress", "added item must be in progress");
      if (item.type === "message") {
        assert.equal(item.role, "assistant");
        assert.deepEqual(item.content, []);
      } else if (item.type === "function_call") {
        assert.equal(item.arguments ?? "", "");
        assert.ok(item.call_id && item.name && !callIDs.has(item.call_id), "missing or duplicate function call identity");
        callIDs.add(item.call_id);
      } else {
        assert.deepEqual(item.summary, []);
      }
      items.push({ added: item, parts: [], args: "", argsDone: false });
      continue;
    }

    const state = items[index];
    assert.ok(state && !state.done, "event outside its open output item");
    assert.equal("item" in event ? event.item.id : "item_id" in event ? event.item_id : undefined, state.added.id, "event belongs to another output item");
    switch (event.type) {
      case "response.output_item.done": {
        const outcome = completedItem(event.item, leg);
        assert.equal(outcome.type, state.added.type);
        assert.ok(state.parts.every(part => part.phase === "part-done"), "unfinished content or summary part");
        if (outcome.type === "message") {
          assert.deepEqual(state.parts.map(part => part.value), [outcome.value]);
        } else if (outcome.type === "reasoning") {
          assert.deepEqual(state.parts.map(part => part.value), outcome.summaries);
        } else {
          assert.equal(state.added.type, "function_call");
          assert.ok(state.argsDone, "missing arguments.done");
          assert.deepEqual([outcome.call_id, outcome.name, outcome.arguments], [state.added.call_id, state.added.name, state.args]);
        }
        state.done = outcome;
        break;
      }
      case "response.function_call_arguments.delta":
        assert.equal(state.added.type, "function_call");
        assert.ok(!state.argsDone, "arguments delta after done");
        state.args += event.delta;
        delta(event, driver === "openai-node" ? state.args : event.delta);
        break;
      case "response.function_call_arguments.done":
        assert.equal(state.added.type, "function_call");
        assert.ok(!state.argsDone && state.args.length, "missing arguments deltas or duplicate done");
        assert.equal(event.arguments, state.args);
        if ("name" in event) assert.equal(event.name, state.added.name);
        state.argsDone = true;
        break;
      case "response.content_part.added":
      case "response.reasoning_summary_part.added": {
        const summary = event.type === "response.reasoning_summary_part.added";
        assert.equal(state.added.type, summary ? "reasoning" : "message");
        const partIndex = summary ? event.summary_index : event.content_index;
        assert.equal(partIndex, state.parts.length);
        assert.equal(event.part.type, summary ? "summary_text" : "output_text");
        if (event.part.type === "output_text") assert.deepEqual(event.part.annotations, [], "expected empty output text annotations");
        assert.ok("text" in event.part);
        assert.equal(event.part.text, "");
        state.parts.push({ value: "", phase: "open" });
        break;
      }
      case "response.output_text.delta":
      case "response.reasoning_summary_text.delta": {
        const summary = event.type === "response.reasoning_summary_text.delta";
        assert.equal(state.added.type, summary ? "reasoning" : "message");
        const partIndex = summary ? event.summary_index : event.content_index;
        const part = state.parts[partIndex];
        assert.equal(part?.phase, "open", "delta outside its open part");
        part.value += event.delta;
        delta(event, driver === "openai-node" && !summary ? part.value : event.delta);
        break;
      }
      case "response.output_text.done":
      case "response.reasoning_summary_text.done": {
        const summary = event.type === "response.reasoning_summary_text.done";
        assert.equal(state.added.type, summary ? "reasoning" : "message");
        const partIndex = summary ? event.summary_index : event.content_index;
        const part = state.parts[partIndex];
        assert.equal(part?.phase, "open");
        assert.ok(part.value.length);
        assert.equal(event.text, part.value);
        part.phase = "text-done";
        break;
      }
      case "response.content_part.done":
      case "response.reasoning_summary_part.done": {
        const summary = event.type === "response.reasoning_summary_part.done";
        assert.equal(state.added.type, summary ? "reasoning" : "message");
        const partIndex = summary ? event.summary_index : event.content_index;
        const part = state.parts[partIndex];
        assert.equal(part?.phase, "text-done");
        assert.equal(event.part.type, summary ? "summary_text" : "output_text");
        if (event.part.type === "output_text") assert.deepEqual(event.part.annotations, [], "expected empty output text annotations");
        assert.ok("text" in event.part);
        assert.equal(event.part.text, part.value);
        part.phase = "part-done";
        break;
      }
      default:
        assert.fail(`unexpected output event: ${event.type}`);
    }
  }
  assert.equal(interim.length, expectedInterim.length, "SDK did not observe every interim event");
  for (const [i, expected] of expectedInterim.entries()) {
    assert.deepEqual(interim[i], expected, "SDK interim event differs in identity, order or value");
  }
  assert.ok(items.length, "completed response has no items");
  const outcomes = items.map(({ done }) => {
    assert.ok(done, "missing output_item.done");
    return done;
  });
  assert.equal(capture.text, outcomes.flatMap(item => item.type === "message" ? [item.value] : []).join(""));
  assert.deepEqual(capture.calls, outcomes.flatMap(item => item.type === "function_call" ? [{ call_id: item.call_id, name: item.name, arguments: item.arguments }] : []));
  assert.ok(final, "SDK did not complete");
  const terminalUsage = usage(terminal.response);
  for (const response of [terminal.response, final]) {
    assert.equal(response.id, created.response.id);
    assert.equal(response.model, created.response.model);
    const terminalOutcome = recordedResponsesOutcome(response, leg);
    assert.equal(terminalOutcome.outcomes.length, items.length, "completed response is missing the recorded item");
    assert.deepEqual(response.output.map(item => item.id), items.map(item => item.added.id));
    assert.deepEqual(terminalOutcome, { outcomes, usage: terminalUsage });
  }
  return { outcomes, trace: recordedResponsesTrace(events), usage: terminalUsage };
}

export function compareResponses(mounted: ReturnType<typeof observeResponses>[], direct: ReturnType<typeof observeResponses>[]) {
  assert.deepEqual(mounted, direct, "mounted SDK stream differs from the independent direct SDK observation");
}
