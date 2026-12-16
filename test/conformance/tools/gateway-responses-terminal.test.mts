import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { test, type TestContext } from "node:test";
import OpenAI from "openai";
import { Agent } from "undici";
import { verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { loadQuota, replyNative, startTerminalBackend } from "./gateway-responses-terminal-cases.mts";
import { captureResponsesTermination } from "./gateway-responses-termination-node.mts";
import { assertClosedTextItems, assertDirectQuota, assertInterrupted, terminalEvents, type TerminalCapture } from "./gateway-responses-termination.mts";
import { prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { officialClientPin } from "./official-profile.mts";

const root = dirname(import.meta.dirname);

function splitCancellationStream(t: TestContext, holdSourceCancellation = false) {
  const text = "visible partial output";
  const delta = { type: "response.output_text.delta", item_id: "msg_split", output_index: 0, content_index: 0, delta: text };
  const response = { id: "resp_split", object: "response", status: "in_progress", output: [] };
  const wire = [
    { type: "response.created", response },
    { type: "response.in_progress", response },
    { type: "response.output_item.added", output_index: 0, item: { id: delta.item_id, type: "message", role: "assistant", status: "in_progress", content: [] } },
    { type: "response.content_part.added", item_id: delta.item_id, output_index: 0, content_index: 0, part: { type: "output_text", text: "", annotations: [] } },
    delta,
  ].map((event, sequence_number) => `event: ${event.type}\ndata: ${JSON.stringify({ ...event, sequence_number })}\n\n`).join("");
  const prefix = Buffer.from(wire.slice(0, -2));
  const tail = Buffer.from("\n\n");
  const releaseTail = Promise.withResolvers<void>();
  const waitingForTail = Promise.withResolvers<AbortSignal>();
  const sourceCancellation = Promise.withResolvers<void>();
  const releaseCancellation = Promise.withResolvers<void>();
  t.after(() => releaseCancellation.resolve());
  const watchdog = new AbortController();
  const dispatcher = new Agent();
  t.after(() => dispatcher.destroy());
  t.mock.method(globalThis, "fetch", async (_input: RequestInfo | URL, init?: RequestInit) => {
    const signal = init?.signal;
    assert.ok(signal, "SDK fetch needs an abort signal");
    let reads = 0;
    const headers = { "content-type": "text/event-stream" };
    const original = new Response(new ReadableStream<Uint8Array>({
      start(controller) {
        signal.addEventListener("abort", () => {
          if (!holdSourceCancellation) controller.error(signal.reason);
          releaseTail.resolve();
        }, { once: true });
      },
      async pull(controller) {
        if (++reads === 1) { controller.enqueue(prefix); return; }
        if (reads === 2) {
          waitingForTail.resolve(signal);
          await releaseTail.promise;
          if (!signal.aborted) controller.enqueue(tail);
        }
      },
      async cancel() {
        sourceCancellation.resolve();
        if (holdSourceCancellation) await releaseCancellation.promise;
      },
    }, { highWaterMark: 0 }), { headers });
    t.mock.method(original, "clone", () => new Response(new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(prefix);
        signal.addEventListener("abort", () => controller.error(signal.reason), { once: true });
      },
    }), { headers }));
    return original;
  });
  const capture = captureResponsesTermination({ baseURL: "https://127.0.0.1:1/v1/", token: "fixture", request: { stream: true } }, dispatcher,
    "cancel", AbortSignal.any([watchdog.signal, t.signal])) as Promise<TerminalCapture>;
  return { capture, text, wire, releaseTail, waitingForTail, watchdog, sourceCancellation, releaseCancellation };
}

test("Node abort after a split delta retains the exact wire despite a lagging clone", { timeout: 5_000 }, async t => {
  const { capture, text, wire, releaseTail, waitingForTail, watchdog } = splitCancellationStream(t);
  const signal = await waitingForTail.promise;
  assert.equal(signal.aborted, false, "a partial frame must not trigger the caller abort");
  releaseTail.resolve();
  const result = await capture;
  assert.equal(watchdog.signal.aborted, false);
  assert.equal(signal.aborted, true);
  assert.equal(result.events.at(-1)?.type, "response.output_text.delta");
  assert.equal(result.wire, wire);
  assertInterrupted(result, "openai-node", "cancel", text);
});

test("Node watchdog on an unfinished delta is not classified as caller abort", { timeout: 5_000 }, async t => {
  const { capture, waitingForTail, watchdog } = splitCancellationStream(t);
  const signal = await waitingForTail.promise;
  assert.equal(signal.aborted, false);
  watchdog.abort();
  await assert.rejects(capture, OpenAI.APIUserAbortError);
});

test("Node observes source cancellation after abort under the watchdog", { timeout: 5_000 }, async t => {
  for (const acknowledged of [true, false]) await t.test(acknowledged ? "delayed acknowledgment" : "pending at watchdog", async t => {
    const { capture, text, waitingForTail, sourceCancellation, releaseTail, watchdog, releaseCancellation } = splitCancellationStream(t, true);
    const signal = await waitingForTail.promise;
    releaseTail.resolve();
    await sourceCancellation.promise;
    assert.equal(signal.aborted, true, "SDK should abort before waiting for source cancellation");
    if (acknowledged) {
      releaseCancellation.resolve();
      assertInterrupted(await capture, "openai-node", "cancel", text);
      assert.equal(watchdog.signal.aborted, false);
    } else {
      const reason = new Error("source cancellation did not settle before the watchdog");
      watchdog.abort(reason);
      await assert.rejects(capture, error => error === reason);
    }
  });
});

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
