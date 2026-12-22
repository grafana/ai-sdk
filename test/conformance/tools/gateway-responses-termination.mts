import assert from "node:assert/strict";
import type { ResponseStreamEvent, Response } from "openai/resources/responses/responses";

export type ResponsesDriver = "openai-go" | "openai-node";
export const responsesDrivers = ["openai-go", "openai-node"] as const;

type SDKOutcome =
  | { kind: "http-error"; status: number; code: string; message?: string }
  | { kind: "stream-error"; code: string }
  | { kind: "resolved"; status: Response["status"]; text: string; error: Response["error"]; incomplete: Response["incomplete_details"] }
  | { kind: "aborted" | "eof" | "transport-error" };

export interface TerminalCapture {
  status: number;
  media: string;
  wireEnd: "eof" | "interrupted" | "unread";
  wire: string;
  events: ResponseStreamEvent[];
  sdk: SDKOutcome;
  sdkTerminal?: { kind: typeof terminalTypes[number]; status: Response["status"] };
  abortTriggered: boolean;
}

export const terminalTypes = ["response.completed", "response.incomplete", "response.failed"] as const;
export const quotaCode = "insufficient_quota";
const publicRateLimit = { code: "rate_limit_exceeded", message: "rate limit exceeded" };
const failedErrors = {
  overload: { code: "unavailable", message: "service unavailable" },
  premature: { code: "upstream_error", message: "upstream failure" },
} as const;

export function terminalEvents(wire: string, allowPartial = false): ResponseStreamEvent[] {
  const frames = wire.split(/\r?\n\r?\n/);
  const remainder = frames.pop();
  if (!allowPartial) assert.equal(remainder, "", "unterminated Responses SSE frame");
  return frames.map(frame => {
    const [event, data, ...other] = frame.split(/\r?\n/);
    assert.ok(event.startsWith("event: ") && data?.startsWith("data: ") && !other.length, "unexpected Responses SSE framing");
    const payload = JSON.parse(data.slice(6)) as ResponseStreamEvent;
    assert.equal(payload.type, event.slice(7), "SSE name differs from its payload type");
    return payload;
  });
}

function assertProjection(capture: TerminalCapture, events: ResponseStreamEvent[], driver: ResponsesDriver) {
  assert.deepEqual(capture.events.map(e => [e.type, e.sequence_number]), events.map(e => [e.type, e.sequence_number]), "SDK observed a different event order");
  const terminal = events.find(event => terminalTypes.some(type => type === event.type));
  if (terminal && "response" in terminal) {
    const sdk = capture.events.find(event => event.type === terminal.type);
    assert.ok(sdk && "response" in sdk, "SDK terminal payload missing");
    const project = ({ status, model, id, created_at, usage, output, error, incomplete_details }: Response) =>
      ({ status, model, id, created_at, usage, output, error, incomplete_details });
    assert.deepEqual(project(sdk.response), project(terminal.response), "SDK terminal differs from the raw wire");
    if (driver === "openai-go") assert.deepEqual(capture.sdkTerminal, { kind: terminal.type, status: terminal.response.status });
  } else {
    assert.equal(capture.sdkTerminal, undefined, "SDK claimed a terminal not present on the wire");
  }
}

function stream(capture: TerminalCapture, terminal?: typeof terminalTypes[number], allowPartial = false) {
  assert.equal(capture.status, 200);
  assert.equal(capture.media?.split(";", 1)[0], "text/event-stream");
  const events = terminalEvents(capture.wire, allowPartial);
  assert.deepEqual(events.map(e => e.sequence_number), events.map((_, index) => index), "non-contiguous Responses event sequence");
  const terminals = events.filter(event => terminalTypes.some(type => type === event.type));
  assert.deepEqual(terminals.map(e => e.type), terminal ? [terminal] : [], "wrong Responses terminal cardinality or kind");
  if (terminal) assert.equal(events.at(-1), terminals[0], "data follows Responses terminal");
  return events;
}

export function assertDirectQuota(capture: TerminalCapture, driver: ResponsesDriver, nativeWire: string) {
  // Go stops reading at the nested error. The independent Node capture witnesses the full fixed tape.
  if (driver === "openai-node") {
    assert.ok(capture.wire === nativeWire, "direct Node wire differs from the pinned quota tape");
    assert.ok(capture.wireEnd === "eof" || capture.wireEnd === "interrupted", "direct Node wire observation did not end");
  } else {
    assert.ok(nativeWire.startsWith(capture.wire), "direct Go wire differs from the pinned quota tape prefix");
    if (capture.wire !== nativeWire) assert.equal(capture.wireEnd, "unread", "Go quota stream ended before the pinned native terminal");
    assert.equal(terminalEvents(capture.wire, true)[2]?.type, "error", "Go did not read the quota error frame");
  }
  const [created, progress, failure, terminal] = stream({ ...capture, wire: nativeWire }, "response.failed");
  assert.equal(created?.type, "response.created");
  assert.equal(progress?.type, "response.in_progress");
  assert.equal(failure?.type, "error");
  assert.equal(terminal?.type, "response.failed");
  assert.deepEqual(capture.events.map(e => e.type), [created.type, progress.type]);
  assert.equal(capture.sdkTerminal, undefined);
  assert.deepEqual(capture.sdk, { kind: "stream-error", code: quotaCode });
  assert.ok("error" in failure, "missing nested native quota error");
  const error = failure.error as { code: string; type: string; message: string; param: unknown };
  assert.equal(error.code, quotaCode);
  assert.equal(error.type, quotaCode);
  assert.equal(error.param, null);
  for (const response of [created.response, progress.response, terminal.response]) {
    assert.equal(response.id, "resp_05500b38c2cd9bfc00691c7c9d222481a3b595421266dab424");
    assert.equal(response.created_at, 1763474589);
    assert.equal(response.model, "gpt-5-nano-2025-08-07");
    assert.deepEqual(response.output, []);
    assert.equal(response.usage, null);
    assert.equal(response.incomplete_details, null);
  }
  assert.equal(terminal.response.status, "failed");
  assert.equal(terminal.response.error?.code, quotaCode);
  assert.equal(error.message, terminal.response.error?.message);
  assert.match(error.message, /^You exceeded your current quota/);
}

export function assertMountedQuota(capture: TerminalCapture, redacted: string) {
  assertRedacted(capture, redacted);
  assert.equal(capture.status, 429);
  assert.equal(capture.wireEnd, "eof");
  assert.equal(capture.media, "application/json");
  assert.deepEqual(JSON.parse(capture.wire), { error: { ...publicRateLimit, type: "rate_limit_error", param: null } });
  assert.deepEqual(capture.events, []);
  assert.equal(capture.sdkTerminal, undefined);
  assert.deepEqual(capture.sdk, { kind: "http-error", status: 429, ...publicRateLimit });
}

interface MountedIdentity { model: string; started: number; finished: number }

function assertMountedIdentity(events: ResponseStreamEvent[], identity: MountedIdentity) {
  const [created, progress] = events;
  assert.equal(created?.type, "response.created");
  assert.equal(progress?.type, "response.in_progress");
  const { id, model, created_at } = created.response;
  assert.match(id, /^resp_[0-9a-f]{32}$/);
  assert.equal(model, identity.model);
  assert.ok(Number.isSafeInteger(created_at) && created_at >= identity.started && created_at <= identity.finished, "bad mounted timestamp");
  for (const event of events) {
    if (!("response" in event)) continue;
    assert.equal(event.response.id, id);
    assert.equal(event.response.created_at, created_at);
    assert.equal(event.response.model, model);
  }
  for (const { response } of [created, progress]) {
    assert.equal(response.status, "in_progress");
    assert.deepEqual(response.output, []);
    assert.equal(response.error, null);
    assert.equal(response.incomplete_details, null);
  }
}

function textOf(response: Response) {
  return response.output.flatMap(item => item.type === "message" ? item.content : [])
    .flatMap(part => part.type === "output_text" ? [part.text] : []).join("");
}

function deltas(events: ResponseStreamEvent[]) {
  return events.flatMap(event => event.type === "response.output_text.delta" ? [event.delta] : []);
}

function assertOutput(capture: TerminalCapture, events: ResponseStreamEvent[], expectedText: string) {
  assert.equal(deltas(events).join(""), expectedText, "missing or changed wire deltas before termination");
  assert.deepEqual(deltas(capture.events), deltas(events), "SDK deltas differ from the raw wire");
}

export function assertClosedTextItems(events: ResponseStreamEvent[], response: Response) {
  const itemEvents = events.filter(event => "output_index" in event);
  assert.ok(itemEvents.every(event => event.output_index >= 0 && event.output_index < response.output.length), "unexpected output index");
  for (const [index, item] of response.output.entries()) {
    assert.equal(item.type, "message");
    assert.equal(item.role, "assistant");
    assert.equal(item.status, response.status === "incomplete" && index === response.output.length - 1 ? "incomplete" : "completed");
    assert.equal(item.content.length, 1);
    const output = item.content[0];
    assert.equal(output.type, "output_text");
    const [added, part, ...rest] = itemEvents.filter(event => event.output_index === index);
    assert.equal(added?.type, "response.output_item.added");
    assert.equal(added.item.id, item.id);
    assert.equal(added.item.type, "message");
    assert.deepEqual(added.item.content, [], "text item opened with content");
    assert.equal(part?.type, "response.content_part.added");
    assert.equal(part.part.type, "output_text");
    assert.equal(part.part.text, "", "text part opened with text");
    const [textDone, partDone, itemDone] = rest.splice(-3);
    assert.equal(textDone?.type, "response.output_text.done");
    assert.equal(partDone?.type, "response.content_part.done");
    assert.equal(itemDone?.type, "response.output_item.done");
    assert.ok(rest.every(event => event.type === "response.output_text.delta"), "unexpected text lifecycle event");
    for (const event of [part, ...rest, textDone, partDone]) {
      assert.ok("item_id" in event && "content_index" in event && event.item_id === item.id && event.content_index === 0, "misassociated text event");
    }
    assert.equal(deltas(rest).join(""), output.text);
    assert.equal(textDone.text, output.text);
    assert.deepEqual(partDone.part, output);
    assert.deepEqual(itemDone.item, item, "item-done differs from terminal output");
  }
}

function assertRedacted(capture: TerminalCapture, redacted: string) {
  assert.ok(redacted && !JSON.stringify(capture).includes(redacted), "provider diagnostic reached the public client");
}

export function assertMountedFailed(capture: TerminalCapture, driver: ResponsesDriver, identity: MountedIdentity, expectedText: string, redacted: string, cause: keyof typeof failedErrors, closed: boolean) {
  assertRedacted(capture, redacted);
  const events = stream(capture, "response.failed");
  assert.equal(capture.wireEnd, "eof");
  assertMountedIdentity(events, identity);
  assertProjection(capture, events, driver);
  assertOutput(capture, events, expectedText);
  const terminal = events.at(-1);
  assert.equal(terminal?.type, "response.failed");
  assert.equal(terminal.response.status, "failed");
  assert.equal(textOf(terminal.response), expectedText);
  assert.equal(terminal.response.incomplete_details, null);
  const error = failedErrors[cause];
  assert.deepEqual(terminal.response.error, error, "wrong normalized failure category");
  if (closed) assertClosedTextItems(events, terminal.response);
  assert.deepEqual(capture.sdk, driver === "openai-node"
    ? { kind: "resolved", status: "failed", text: expectedText, error, incomplete: null }
    : { kind: "eof" });
}

type IncompleteReason = "max_output_tokens" | "content_filter";
export interface IncompleteExpectation {
  reason: IncompleteReason;
  text: string;
  usage: { input: number; cached: number; output: number; reasoning: number };
}

export function assertMountedIncomplete(capture: TerminalCapture, driver: ResponsesDriver, identity: MountedIdentity, expected: IncompleteExpectation) {
  const events = stream(capture, "response.incomplete");
  assert.equal(capture.wireEnd, "eof");
  assertMountedIdentity(events, identity);
  assertProjection(capture, events, driver);
  assertOutput(capture, events, expected.text);
  const terminal = events.at(-1);
  assert.equal(terminal?.type, "response.incomplete");
  assert.equal(terminal.response.status, "incomplete");
  assert.equal(terminal.response.error, null);
  assert.deepEqual(terminal.response.incomplete_details, { reason: expected.reason });
  assert.equal(textOf(terminal.response), expected.text);
  assertClosedTextItems(events, terminal.response);
  const usage = terminal.response.usage;
  assert.ok(usage, "incomplete terminal did not report usage");
  assert.deepEqual([usage.input_tokens, usage.input_tokens_details.cached_tokens, usage.output_tokens, usage.output_tokens_details.reasoning_tokens, usage.total_tokens],
    [expected.usage.input, expected.usage.cached, expected.usage.output, expected.usage.reasoning, expected.usage.input + expected.usage.output]);
  assert.deepEqual(capture.sdk, driver === "openai-node"
    ? { kind: "resolved", status: "incomplete", text: expected.text, error: null, incomplete: { reason: expected.reason } }
    : { kind: "eof" });
}

export function assertInterrupted(capture: TerminalCapture, driver: ResponsesDriver, cause: "transport" | "cancel" | "deadline", expectedText: string, identity?: MountedIdentity) {
  const events = stream(capture, undefined, cause === "transport");
  if (identity) assertMountedIdentity(events, identity);
  assertProjection(capture, events, driver);
  assertOutput(capture, events, expectedText);
  assert.equal(capture.abortTriggered, cause === "cancel", "explicit abort did not follow a delta");
  if (cause === "transport") {
    assert.equal(capture.wireEnd, "interrupted", "truncation did not interrupt the HTTP body");
    assert.deepEqual(capture.sdk, { kind: "transport-error" });
  } else if (cause === "cancel") {
    assert.equal(capture.wireEnd, "interrupted");
    assert.deepEqual(capture.sdk, { kind: "aborted" });
  } else {
    assert.ok(capture.wireEnd === "eof" || capture.wireEnd === "interrupted", "deadline did not end the HTTP body");
    if (capture.sdk.kind === "resolved") {
      assert.equal(driver, "openai-node");
      assert.deepEqual(capture.sdk, { kind: "resolved", status: "in_progress", text: expectedText, error: null, incomplete: null });
    } else {
      assert.ok(capture.sdk.kind === "transport-error" || (driver === "openai-go" && capture.sdk.kind === "eof"), "unexpected SDK outcome at test-host deadline");
    }
  }
}
