import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { basename, join } from "node:path";
import test from "node:test";
import { parse } from "yaml";
import type { RequestSnapshot } from "./common.mts";
import type { Result } from "./gateway-conformance-report.mts";
import { nativeReply } from "./gateway-chat-native.mts";
import { continuationRow, nodeCompatibleTokenLimitFallback, nodeResponsesContinuation } from "./gateway-chat-protocol.mts";
import { startNativeScript } from "./gateway-inbound-native.mts";
import { captureInboundDriver, inboundInventory } from "./gateway-inbound.mts";

const R = "openai-responses", C = "openai-chat-completions", A = "anthropic-messages";
const direct = [R, C, A];
const mixed = direct.map(backend => `${R}-to-${backend}`);

test("Chat inventory retains each legacy protocol client/backend combination", () => {
  const expected: [string, string[], string[]][] = [
    ["chat-text-stream", [R], [R]],
    ["chat-unary-identity", [R], direct],
    ["chat-warnings", [R], [A]],
    ["chat-semantic-defaults", [R], []],
    ["chat-tool-continuation", [R], direct],
    ["chat-tool-stream", [R], direct],
    ["chat-partial-and-empty", [], [C]],
    ["chat-empty-tool-args", [], [A]],
    ["chat-multiple-choices-refused", [], direct],
    ["chat-structured", [R], [R, C]],
    ["chat-structured-invalid", [R], []],
    ["chat-reasoning", [R], []],
    ["chat-parallel-fallback", [`${R}-to-${C}`], mixed],
    ["chat-parallel-fallback-anthropic", [`${R}-to-${A}`], []],
    ["chat-token-limit-fallback", [], [`${C}-to-${C}`]],
  ];
  const ids = expected.flatMap(([scenario, go, node]) => [
    ...go.map(backend => `inbound/${scenario}/${backend}/openai-go`),
    ...node.map(backend => `inbound/${scenario}/${backend}/openai-node`),
  ]);
  const rows = inboundInventory({ "openai-go": "test-go", "openai-node": "test-node" })
    .filter(row => row.inboundAPI === "openai-chat-completions");
  assert.deepEqual(rows.map(row => row.id).sort(), ids.sort());
  for (const row of rows) {
    assert.equal(row.host, "platform-test-host");
    assert.equal(row.source, "synthetic");
  }
});

test("the Node driver sends both token-limit spellings in unary and streaming calls", async () => {
  const leg = { provider: "openai-compatible", model: "legacy", id: "legacy-response" } as const;
  const key = "synthetic-frontend-key";
  const backend = await startNativeScript({ legs: [leg], key, alias: "chat",
    replies: [false, true, false, true].map(stream => nativeReply(leg, "text", stream)) });
  try {
    const { providers } = parse(backend.catalog);
    const status: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
    const capture = await captureInboundDriver(status, process.execPath,
      ["--import", "tsx", join(import.meta.dirname, "gateway-chat-node.mts")], {
        cwd: import.meta.dirname, timeout: 10_000,
        input: { baseURL: `${providers.replay0.baseURL}/`, token: key, model: "chat", prompt: "hello", scenario: "chat-token-limit-fallback" },
      });
    assert.equal(status.invoked, true);
    nodeCompatibleTokenLimitFallback.checkOutcome(capture);
    assert.deepEqual(backend.session.requests.map(({ body }) => {
      const request = { ...body as Record<string, unknown> };
      delete request.model;
      delete request.messages;
      return request;
    }), [{ max_tokens: 17 }, { max_tokens: 17, stream: true },
      { max_completion_tokens: 29 }, { max_completion_tokens: 29, stream: true }]);
  } finally {
    await backend.close();
  }
  assert.deepEqual(backend.session.errors, []);
});

test("the token-limit oracle checks each leg's mode, limit, and opposite-field absence", async () => {
  const row = nodeCompatibleTokenLimitFallback;
  assert.ok(row.prepareBackend);
  const backend = await row.prepareBackend("synthetic-backend-key");
  try {
    const { providers, models } = parse(backend.catalog);
    assert.equal(providers.replay0.useMaxCompletionTokens, true);
    assert.ok(!Object.hasOwn(providers.replay1, "useMaxCompletionTokens"));
    assert.deepEqual(models["public/conformance"].primary, { provider: "replay0", model: "reasoning" });
    assert.deepEqual(models["public/conformance"].fallback, [{ provider: "replay1", model: "legacy" }]);
  } finally {
    await backend.close();
  }
  const requests: RequestSnapshot[] = [
    { model: "reasoning", max_completion_tokens: 17 }, { model: "legacy", max_tokens: 17 },
    { model: "reasoning", max_completion_tokens: 17, stream: true }, { model: "legacy", max_tokens: 17, stream: true },
    { model: "reasoning", max_completion_tokens: 29 }, { model: "legacy", max_tokens: 29 },
    { model: "reasoning", max_completion_tokens: 29, stream: true }, { model: "legacy", max_tokens: 29, stream: true },
  ].map(body => ({ method: "POST", path: "/v1/chat/completions", headers: {}, body: { ...body, store: false } }));
  row.checkRequests(requests);
  assert.throws(() => row.checkRequests(requests.slice(0, -1)), /native request count/);
  for (const [attempt, change, expectedError] of [
    [0, { max_tokens: null }, /max_tokens absent/], [7, { max_completion_tokens: 29 }, /max_completion_tokens absent/],
    [1, { stream: "true" }, /native streaming mode/], [2, { stream: false }, /native streaming mode/],
    [5, { max_tokens: 17 }, /native max_tokens/],
    [4, { model: "legacy" }, /native model/],
  ] as const) {
    const bad = requests.map((request, index) => attempt === index
      ? { ...request, body: { ...request.body as object, ...change } } : request);
    assert.throws(() => row.checkRequests(bad), expectedError);
  }
});

function verifySensitivity(capture: unknown, requests: RequestSnapshot[]) {
  nodeResponsesContinuation.checkOutcome(capture);
  nodeResponsesContinuation.checkRequests(requests);
  const corrupted = structuredClone(requests);
  const input = (corrupted[1].body as { input: Record<string, unknown>[] }).input;
  const result = input.find(item => item.type === "function_call_output");
  assert.ok(result);
  result.call_id = "wrong_result_id";
  nodeResponsesContinuation.checkOutcome(capture);
  assert.throws(() => nodeResponsesContinuation.checkRequests(corrupted), /native tool-result call ID/);
}

test("corrupting only the outbound tool-result ID fails the native oracle, not the SDK oracle", () => {
  const capture = { completed: true, continuation: {
    finish: "tool_calls", id: "call_weather", name: "weather", arguments: '{"city":"Rio"}', text: "hello",
  } };
  const request = (input: unknown[]): RequestSnapshot => ({
    method: "POST", path: "/v1/responses", headers: {}, body: { model: "gpt-4o-mini", store: false, input },
  });
  verifySensitivity(capture, [request([]), request([
    { type: "function_call", call_id: "call_weather", name: "weather", arguments: '{"city":"Rio"}' },
    { type: "function_call_output", call_id: "call_weather", output: "sunny" },
  ])]);
});

const evidence = process.env.CHAT_CONTINUATION_EVIDENCE;
if (evidence) {
  test("the mounted SDK continuation evidence fails on a corrupt outbound ID", () => {
    const entries = readdirSync(evidence);
    assert.equal(entries.length, 1, "expected a single exact-row evidence directory");
    const run = join(evidence, entries[0]);
    const report = JSON.parse(readFileSync(join(run, "report.json"), "utf8")) as {
      scope: string; candidate: { revision: string }; rows: Result[]; errors: string[];
    };
    assert.equal(report.scope, "filtered");
    assert.deepEqual(report.errors, []);
    assert.equal(report.rows.length, 1);
    const [row] = report.rows;
    assert.equal(row.id, continuationRow);
    assert.equal(row.invoked, true);
    assert.equal(row.outcome, "passed");
    assert.equal(row.failedStage, null);
    assert.ok(row.artifact);
    assert.equal(basename(row.artifact), row.artifact);
    const artifact = JSON.parse(readFileSync(join(run, row.artifact), "utf8")) as {
      capture: unknown; requests: RequestSnapshot[]; credentialMatched: boolean;
    };
    assert.equal(artifact.credentialMatched, true);
    verifySensitivity(artifact.capture, artifact.requests);
    console.log(`Verified corrupt outbound ID rejection at native-request for ${row.id} from candidate ${report.candidate.revision}`);
  });
}
