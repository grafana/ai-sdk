import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { basename, join } from "node:path";
import test from "node:test";
import type { RequestSnapshot } from "./common.mts";
import type { Result } from "./gateway-conformance-report.mts";
import { continuationRow, nodeResponsesContinuation } from "./gateway-chat-protocol.mts";
import { inboundInventory } from "./gateway-inbound.mts";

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
  ];
  const ids = expected.flatMap(([scenario, go, node]) => [
    ...go.map(backend => `inbound/${scenario}/${backend}/openai-go`),
    ...node.map(backend => `inbound/${scenario}/${backend}/openai-node`),
  ]);
  const protocolScenarios = new Set(expected.map(([scenario]) => scenario));
  const rows = inboundInventory({
    "openai-go": "test-go", "openai-node": "test-node",
    "anthropic-go": "test-go", "anthropic-node": "test-node",
  })
    .filter(row => row.inboundAPI === "openai-chat-completions" && protocolScenarios.has(row.scenario));
  assert.deepEqual(rows.map(row => row.id).sort(), ids.sort());
  for (const row of rows) {
    assert.equal(row.host, "platform-test-host");
    assert.equal(row.source, "synthetic");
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
