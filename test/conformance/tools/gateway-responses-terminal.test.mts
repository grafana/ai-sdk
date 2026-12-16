import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { loadQuota, replyNative, startTerminalBackend } from "./gateway-responses-terminal-cases.mts";
import { captureResponsesTermination } from "./gateway-responses-termination-node.mts";
import { assertDirectQuota, assertInterrupted, terminalEvents, type TerminalCapture } from "./gateway-responses-termination.mts";
import { prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { officialClientPin } from "./official-profile.mts";

const root = dirname(import.meta.dirname);

test("the pinned Node SDK throws on the imported nested quota error, not on the raw failed terminal", async t => {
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
  const capture = async (mode: "observe" | "cancel" = "observe") => await captureResponsesTermination({ baseURL: backend.url, request: quota.request, token }, dispatcher, mode) as TerminalCapture;
  const quotaObservation = await capture();
  assert.equal(native.requests, 1);
  backend.stop();
  assertDirectQuota(quotaObservation, "openai-node");
  const last = quotaObservation.wire.lastIndexOf("event: response.failed");
  assert.ok(last > 0);
  const prefix = quotaObservation.wire.slice(0, last);
  const terminal = quotaObservation.wire.slice(last);
  for (const invalid of [prefix, quotaObservation.wire + terminal, prefix + terminal.replace("event: response.failed", "event: response.completed")]) {
    assert.throws(() => assertDirectQuota({ ...quotaObservation, wire: invalid }, "openai-node"));
  }
  assert.throws(() => assertDirectQuota({ ...quotaObservation, sdk: { kind: "aborted" } }, "openai-node"));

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
  assert.equal((await canceled.listenerClosed).ended, false);
  assert.throws(() => assertInterrupted({ ...aborted, abortTriggered: false }, "openai-node", "cancel", text), /explicit abort/);
  assert.deepEqual(backend.errors, []);
});
