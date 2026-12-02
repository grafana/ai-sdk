import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import type { RequestSnapshot } from "./common.mts";
import { chatPlatformScenarios, postOutput } from "./gateway-chat-platform.mts";
import { nativeReply } from "./gateway-chat-native.mts";
import { startNativeScript } from "./gateway-inbound-native.mts";
import { checkChatInventory, inboundInventory } from "./gateway-inbound.mts";
import { checkResults, type Result } from "./gateway-conformance-report.mts";

const rows = inboundInventory({
  "openai-go": "go-pin", "openai-node": "node-pin",
  "anthropic-go": "go-pin", "anthropic-node": "node-pin",
});
const compatible = chatPlatformScenarios.find(row => row.id === "chat-cancellation" && row.provider === "openai-compatible")!;
const compatibleID = rows.find(row => row.contract === compatible)!.id;
const postOutputID = rows.find(row => row.contract === postOutput)!.id;

function result(row: typeof rows[number]): Result {
  return { ...row, invoked: true, selector: `--row ${row.id}`, outcome: "passed", failedStage: null, errors: [] };
}

test("removing a Chat registration or an observed result cannot silently shrink the required inventory", () => {
  assert.deepEqual(checkChatInventory(rows), []);
  assert.deepEqual(checkChatInventory(rows.filter(row => row.id !== compatibleID)), [`missing result: ${compatibleID}`]);
  assert.deepEqual(checkResults(rows, rows.filter(row => row.id !== compatibleID).map(result)), [`missing result: ${compatibleID}`]);
});

test("a terminal compatible native response cannot masquerade as a held-stream disconnect", async () => {
  const key = "test-backend-key";
  const target = { provider: "openai-compatible", model: "gpt-4o-mini", id: "chat_test", providerName: "custom-vendor" } as const;
  const fixture = await startNativeScript({ key, alias: "chat", legs: [target], replies: [nativeReply(target, "text", true), nativeReply(target)] });
  try {
    const url = fixture.origins[0] + "/v1/chat/completions";
    const request = (stream: boolean) => fetch(url, { method: "POST", headers: { authorization: `Bearer ${key}` },
      body: JSON.stringify({ model: target.model, stream, store: false }) });
    const stream = await request(true);
    assert.match(await stream.text(), /data: \[DONE\]/);
    const observation = await fetch(fixture.disconnectURL, { signal: AbortSignal.timeout(2_000) });
    assert.equal(observation.status, 409);
    await (await request(false)).text();
    assert.throws(() => compatible.checkRequests(fixture.session.requests, fixture.evidence()), /not held open/);
    assert.throws(() => compatible.checkOutcome({ completed: true, firstText: "hello", aborted: true, disconnected: false,
      turns: [{ text: "hello" }] }), /waited for native disconnect/);
  } finally {
    await fixture.close();
  }
});

const evidenceRoot = process.env.CHAT_PLATFORM_EVIDENCE;
test("mounted evidence: native count, missing result, held disconnect, catalog isolation, and sanitization", { skip: !evidenceRoot }, () => {
  const reports = readdirSync(evidenceRoot!).filter(name => name.startsWith("conformance-"));
  assert.equal(reports.length, 1, "one full inbound report directory");
  const dir = join(evidenceRoot!, reports[0]);
  const report = JSON.parse(readFileSync(join(dir, "report.json"), "utf8")) as {
    scope: string; filter: { lane: string }; expectedRows: string[]; rows: Result[]; errors: string[];
    candidate: { revision: string; checkoutStatus: string };
  };
  assert.equal(report.scope, "full-lane");
  assert.deepEqual(report.filter, { lane: "inbound" });
  assert.deepEqual(report.errors, []);
  assert.equal(report.candidate.checkoutStatus, "");
  if (process.env.CHAT_CANDIDATE_REVISION) assert.equal(report.candidate.revision, process.env.CHAT_CANDIDATE_REVISION);
  assert.ok(report.rows.length && report.rows.every(row => row.outcome === "passed" && row.invoked));
  const expected = report.expectedRows.map(id => ({ id })) as Result[];
  assert.deepEqual(checkChatInventory(report.rows), []);
  assert.deepEqual(checkResults(expected, report.rows.filter(row => row.id !== compatibleID)), [`missing result: ${compatibleID}`]);

  function witness(id: string) {
    const row = report.rows.find(row => row.id === id);
    assert.ok(row?.artifact);
    const raw = readFileSync(join(dir, row.artifact), "utf8");
    assert.doesNotMatch(raw, /(?:backend-|catalog-|glsa_)[0-9a-f]{8}-[0-9a-f]{4}|private-upstream-secret|eyJ[\w-]+\.[\w-]+\.[\w-]+/);
    return JSON.parse(raw) as { capture: unknown; requests: RequestSnapshot[]; native: unknown; credentialMatched: boolean };
  }
  const cancellation = witness(compatibleID);
  assert.equal(cancellation.credentialMatched, true);
  compatible.checkRequests(cancellation.requests, cancellation.native);
  compatible.checkOutcome(cancellation.capture);
  assert.throws(() => compatible.checkRequests(cancellation.requests, { held: true, prematureDisconnect: false }), /before teardown/);
  for (const topology of ["self-hosted", "cloud"]) {
    const contract = chatPlatformScenarios.find(scenario => scenario.id === `chat-catalog-${topology}`)!;
    const row = rows.find(row => row.contract === contract)!;
    const catalog = witness(row.id);
    assert.equal(catalog.credentialMatched, true);
    contract.checkRequests(catalog.requests, catalog.native);
    contract.checkOutcome(catalog.capture);
  }
  const truncated = witness(postOutputID);
  postOutput.checkOutcome(truncated.capture);
  postOutput.checkRequests(truncated.requests, truncated.native);
  const first = truncated.requests[0];
  const extraFallback = { ...first, body: { ...first.body as object, model: "claude-3-5-haiku-20241022" } };
  assert.throws(() => postOutput.checkRequests([...truncated.requests, extraFallback], truncated.native), /native request count/);
});
