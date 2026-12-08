import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { basename, join } from "node:path";
import test from "node:test";
import { parse } from "yaml";
import type { RequestSnapshot } from "./common.mts";
import { chatPlatformScenarios, postOutput } from "./gateway-chat-platform.mts";
import { nativeReply } from "./gateway-chat-native.mts";
import { startNativeScript } from "./gateway-inbound-native.mts";
import { checkChatInventory, inboundInventory } from "./gateway-inbound.mts";
import { checkResults, type Result } from "./gateway-conformance-report.mts";

const rows = inboundInventory({ "openai-go": "go-pin", "openai-node": "node-pin" });
const compatible = chatPlatformScenarios.find(row => row.id === "chat-cancellation" && row.provider === "openai-compatible")!;
const compatibleID = rows.find(row => row.contract === compatible)!.id;
const postOutputID = rows.find(row => row.contract === postOutput)!.id;

test("same-dialect Anthropic fallback uses one configured provider instance", async () => {
  const row = chatPlatformScenarios.find(row => row.id === "chat-pre-output-fallback")!;
  assert.ok(row.prepareBackend);
  const backend = await row.prepareBackend("test-key");
  try {
    const { providers, models } = parse(backend.catalog);
    assert.deepEqual(Object.keys(providers), ["replay0"]);
    const { primary, fallback } = models["public/conformance"];
    assert.equal(primary.provider, fallback[0].provider);
    assert.notEqual(primary.model, fallback[0].model);
  } finally {
    await backend.close();
  }
});

test("successful fallback SDK output cannot hide malformed native mode or fresh tool history", () => {
  const row = chatPlatformScenarios.find(row => row.id === "chat-pre-output-fallback")!;
  row.checkOutcome({ completed: true, turns: [
    { model: "claude-3-5-haiku-20241022", text: "hello" }, { finishes: ["tool_calls"] },
  ] });
  const request = (body: object): RequestSnapshot => ({ method: "POST", path: "/v1/messages", headers: {}, body });
  const sonnet = { model: "claude-sonnet-4-20250514", messages: [{ role: "user", content: "hello" }] };
  const haiku = { ...sonnet, model: "claude-3-5-haiku-20241022" };
  const tool = { ...sonnet, tools: [{ name: "weather" }] };
  row.checkRequests([request(sonnet), request(haiku), request(tool)]);
  assert.throws(() => row.checkRequests([request(sonnet), request({ ...haiku, stream: "true" }), request(tool)]), /native streaming mode/);
  const stale = { ...tool, messages: [{ role: "user", content: [{ type: "tool_result" }] }] };
  assert.throws(() => row.checkRequests([request(sonnet), request(haiku), request(stale)]), /no result on first turn/);
});

test("an unauthenticated route probe returning 500 cannot pass the auth oracle", () => {
  const { checkOutcome } = chatPlatformScenarios.find(row => row.id === "chat-auth-route-safe-failure")!;
  const capture = { completed: true, attemptsBeforeAllowed: 0, turns: [{ status: 401 }, { status: 404 }, { status: 503, private: false }],
    probes: [401, 401, 404, 405].map(status => ({ status, private: false })) };
  checkOutcome(capture);
  capture.probes[0].status = 500;
  assert.throws(() => checkOutcome(capture), /client error/);
});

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
    assert.throws(() => compatible.checkOutcome({ completed: true, firstText: "hello", heldBeforeAbort: true, aborted: true, disconnected: false,
      turns: [{ text: "hello" }] }), /waited for native disconnect/);
  } finally {
    await fixture.close();
  }
});

for (const phase of ["before-arm", "after-arm-before-abort", "after-abort", "teardown"] as const) {
  test(`held native closure at ${phase} only proves cancellation after a downstream abort and before teardown`, async () => {
    assert.ok(compatible.prepareBackend);
    const key = "test-backend-key";
    const fixture = await compatible.prepareBackend(key);
    assert.ok(fixture.origins?.[0] && fixture.disconnectURL);
    try {
      const controller = new AbortController();
      const stream = await fetch(fixture.origins[0] + "/v1/chat/completions", {
        method: "POST", headers: { authorization: `Bearer ${key}` }, signal: controller.signal,
        body: JSON.stringify({ model: "gpt-4o-mini", stream: true, store: false }),
      });
      const first = await stream.body!.getReader().read();
      assert.match(new TextDecoder().decode(first.value), /hello/);
      const observation = (method: string) => fetch(fixture.disconnectURL!, { method, signal: AbortSignal.timeout(2_000) });
      if (phase !== "before-arm") assert.equal((await observation("HEAD")).status, 204);
      if (phase === "after-abort" || phase === "teardown") assert.equal((await observation("POST")).status, 204);
      if (phase === "teardown") {
        assert.ok(fixture.beginCleanup);
        fixture.beginCleanup();
      }
      controller.abort();
      assert.equal((await observation("GET")).status, phase === "after-abort" ? 204 : 409);
      if (phase === "before-arm" || phase === "after-arm-before-abort") {
        assert.equal((await observation("POST")).status, 409, "the disconnected stream cannot credit a late abort");
      }
      assert.equal((fixture.evidence?.() as { prematureDisconnect: boolean }).prematureDisconnect, phase === "after-abort");
      assert.equal((await observation("HEAD")).status, 409, "the disconnected stream cannot be armed");
    } finally {
      await fixture.close();
    }
  });
}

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
    assert.equal(basename(row.artifact), row.artifact);
    const raw = readFileSync(join(dir, row.artifact), "utf8");
    assert.doesNotMatch(raw, /(?:backend-|catalog-|glsa_)[0-9a-f]{8}-[0-9a-f]{4}|private-upstream-secret|eyJ[\w-]+\.[\w-]+\.[\w-]+/);
    const result = JSON.parse(raw) as {
      capture: unknown; requests: RequestSnapshot[]; requestCount: number; nativeErrors: string[]; native: unknown; credentialMatched: boolean;
    };
    assert.equal(result.requestCount, result.requests.length, "every arrived native request was captured");
    assert.deepEqual(result.nativeErrors, [], "mounted artifact retained native errors");
    return result;
  }
  for (const row of rows.filter(row => row.scenario === "chat-cancellation")) {
    const evidence = witness(row.id);
    assert.equal(evidence.credentialMatched, true);
    row.contract.checkRequests(evidence.requests, evidence.native);
    row.contract.checkOutcome(evidence.capture);
  }
  const cancellation = witness(compatibleID);
  assert.throws(() => compatible.checkRequests(cancellation.requests, { held: true, prematureDisconnect: true }), /downstream abort/);
  assert.throws(() => compatible.checkRequests(cancellation.requests, { held: true, downstreamAbortObserved: true, prematureDisconnect: false }), /before teardown/);
  for (const topology of ["self-hosted", "cloud"]) {
    const row = rows.find(row => row.scenario === `chat-catalog-${topology}`)!;
    const catalog = witness(row.id);
    assert.equal(catalog.credentialMatched, true);
    row.contract.checkRequests(catalog.requests, catalog.native);
    row.contract.checkOutcome(catalog.capture);
  }
  const truncated = witness(postOutputID);
  postOutput.checkOutcome(truncated.capture);
  postOutput.checkRequests(truncated.requests, truncated.native);
  const first = truncated.requests[0];
  const extraFallback = { ...first, body: { ...first.body as object, model: "claude-3-5-haiku-20241022" } };
  assert.throws(() => postOutput.checkRequests([...truncated.requests, extraFallback], truncated.native), /native request count/);
});
