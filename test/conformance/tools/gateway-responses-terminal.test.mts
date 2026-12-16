import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { test } from "node:test";
import { verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { loadQuota, replyNative, startTerminalBackend } from "./gateway-responses-terminal-cases.mts";
import { captureResponsesTermination } from "./gateway-responses-termination-node.mts";
import { assertClosedTextItems, assertDirectQuota, assertInterrupted, terminalEvents, type TerminalCapture } from "./gateway-responses-termination.mts";
import { prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { officialClientPin } from "./official-profile.mts";

const root = dirname(import.meta.dirname);

test("pinned Node SDK quota, interruption and explicit abort controls", { timeout: 12_000 }, async t => {
  verifyChatReferenceVersion(officialClientPin("openai"));
  const directory = mkdtempSync(join(tmpdir(), "responses-terminal-node-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const tls = await prepareResponsesReplayTLS(directory, t.signal);
  const quota = loadQuota(root);
  const backend = await startTerminalBackend(tls, "synthetic-caller");
  t.after(() => backend.close());
  const dispatcher = responsesTLSAgent(tls.cert);
  t.after(() => dispatcher.destroy());
  const token = "synthetic-native-key";
  const native = backend.start(quota.request, token, res => replyNative(res, "imported-quota", quota.response));
  const capture = async (mode: "observe" | "cancel" = "observe") => await captureResponsesTermination({ baseURL: backend.url, request: quota.request, token }, dispatcher, mode, AbortSignal.timeout(3_000)) as TerminalCapture;
  const quotaObservation = await capture();
  assert.equal(native.requests, 1);
  backend.stop();
  const nativeWire = quota.response.toString("utf8");
  assertDirectQuota(quotaObservation, "openai-node", nativeWire);
  assertDirectQuota({ ...quotaObservation, wireEnd: "interrupted" }, "openai-node", nativeWire);
  const last = quotaObservation.wire.lastIndexOf("event: response.failed");
  assert.ok(last > 0);
  const prefix = quotaObservation.wire.slice(0, last);
  const terminal = quotaObservation.wire.slice(last);
  assertDirectQuota({ ...quotaObservation, wire: prefix, wireEnd: "unread" }, "openai-go", nativeWire);
  assert.throws(() => assertDirectQuota({ ...quotaObservation, wire: prefix, wireEnd: "eof" }, "openai-go", nativeWire), /ended before the pinned native terminal/);
  for (const invalid of [prefix, quotaObservation.wire + terminal, prefix + terminal.replace("event: response.failed", "event: response.completed")]) {
    assert.throws(() => assertDirectQuota({ ...quotaObservation, wire: invalid }, "openai-node", nativeWire));
  }
  assert.throws(() => assertDirectQuota({ ...quotaObservation, sdk: { kind: "aborted" } }, "openai-node", nativeWire));

  const truncation = backend.start(quota.request, token, res => replyNative(res, "transport-truncated", quota.response));
  const truncated = await capture();
  assert.equal(truncation.requests, 1);
  assertInterrupted(truncated, "openai-node", "transport", "visible partial output");
  const text = "visible partial output";
  assert.throws(() => assertInterrupted({ ...truncated, sdk: { kind: "eof" } }, "openai-node", "transport", text));
  const parsed = terminalEvents(truncated.wire, true);
  const closedFrames = truncated.wire.slice(0, truncated.wire.lastIndexOf("event: response.failed"));
  const forgedFailure = `${closedFrames}event: response.failed\ndata: ${JSON.stringify({ type: "response.failed", sequence_number: parsed.length })}\n\n`;
  assert.throws(() => assertInterrupted({ ...truncated, wire: forgedFailure }, "openai-node", "transport", text), /terminal cardinality/);
  backend.stop();

  const canceled = backend.start(quota.request, token, res => replyNative(res, "caller-canceled", quota.response));
  const aborted = await capture("cancel");
  assertInterrupted(aborted, "openai-node", "cancel", text);
  assert.equal(canceled.requests, 1);
  const close = await Promise.race([canceled.listenerClosed, delay(2_000, undefined, { ref: false })]);
  assert.ok(close && !close.ended, "explicit abort did not close held native response");
  assert.throws(() => assertInterrupted({ ...aborted, abortTriggered: false }, "openai-node", "cancel", text), /explicit abort/);
  backend.stop();

  backend.start(quota.request, token, res => replyNative(res, "incomplete-length", quota.response));
  const incomplete = terminalEvents((await capture()).wire);
  const lastEvent = incomplete.at(-1);
  assert.equal(lastEvent?.type, "response.incomplete");
  assertClosedTextItems(incomplete, lastEvent.response);
  const droppedDone = incomplete.filter(event => event.type !== "response.output_item.done")
    .map((event, sequence_number) => ({ ...event, sequence_number }));
  assert.throws(() => assertClosedTextItems(droppedDone, lastEvent.response));
  const nonemptyStart = incomplete.map(event => event.type === "response.content_part.added" && event.part.type === "output_text"
    ? { ...event, part: { ...event.part, text: "unreported prefix" } }
    : event);
  assert.throws(() => assertClosedTextItems(nonemptyStart, lastEvent.response), /text part opened with text/);
  assert.deepEqual(backend.errors, []);
});
