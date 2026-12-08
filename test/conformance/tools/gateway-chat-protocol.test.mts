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
  const protocolScenarios = new Set(expected.map(([scenario]) => scenario));
  const rows = inboundInventory({ "openai-go": "test-go", "openai-node": "test-node" })
    .filter(row => row.inboundAPI === "openai-chat-completions" && protocolScenarios.has(row.scenario));
  assert.deepEqual(rows.map(row => row.id).sort(), ids.sort());
  for (const row of rows) {
    assert.equal(row.host, "platform-test-host");
    assert.equal(row.source, "synthetic");
  }
});

const nodePins = { "openai-go": "test-go", "openai-node": "test-node" };

function nodeContract(scenario: string, backend: string) {
  const row = inboundInventory(nodePins).find(row => row.id === `inbound/${scenario}/${backend}/openai-node`);
  assert.ok(row);
  return row.contract;
}

function nativeRequest(path: string, body: object): RequestSnapshot {
  return { method: "POST", path, headers: {}, body };
}

function nodeCapture(baseURL: string, token: string, scenario: string) {
  const status: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
  return captureInboundDriver(status, process.execPath,
    ["--import", "tsx", join(import.meta.dirname, "gateway-chat-node.mts")], {
      cwd: import.meta.dirname, timeout: 10_000, input: { baseURL, token, model: "chat", prompt: "hello", scenario },
    }).then(capture => {
    assert.equal(status.invoked, true);
    return capture;
  });
}

test("the Node driver sends both token-limit spellings in unary and streaming calls", async () => {
  const leg = { provider: "openai-compatible", model: "legacy", id: "legacy-response" } as const;
  const key = "synthetic-frontend-key";
  const backend = await startNativeScript({ legs: [leg], key, alias: "chat",
    replies: [false, true, false, true].map(stream => nativeReply(leg, "text", stream)) });
  try {
    const { providers } = parse(backend.catalog);
    const capture = await nodeCapture(`${providers.replay0.baseURL}/`, key, "chat-token-limit-fallback");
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
    assert.equal(providers.replay1.baseURL, providers.replay0.baseURL, "legacy provider configs share a native URL");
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

test("tool stream SDK success cannot mask missing native mode or wrong tool declarations", () => {
  const row = nodeContract("chat-tool-stream", A);
  const turns = [{ choices: 1, text: "hello", usage: [5], lastEmptyChoiceUsage: 5, finishes: ["stop"] }, {
    choices: 1, usage: [5], lastEmptyChoiceUsage: 5, finishes: ["tool_calls"],
    tools: [{ id: "call_weather", name: "weather", arguments: '{"city":"Rio"}' }],
  }];
  row.checkOutcome({ completed: true, turns });
  const common = { model: "claude-sonnet-4-20250514", messages: [{ role: "user", content: "hello" }] };
  const requested = { ...common, stream: true, tools: [{ name: "weather" }] };
  const requests = [nativeRequest("/v1/messages", { ...common, stream: true }), nativeRequest("/v1/messages", requested)];
  row.checkRequests(requests);
  for (const [body, error] of [
    [{ ...requested, stream: undefined }, /native streaming mode/],
    [{ ...requested, tools: undefined }, /native tools present/],
    [{ ...requested, tools: [{ name: "wrong_tool" }] }, /native tool name/],
    [{ ...requested, messages: [{ role: "user", content: [{ type: "tool_result" }] }] }, /no result on first turn/],
  ] as const) {
    assert.throws(() => row.checkRequests([requests[0], nativeRequest("/v1/messages", body)]), error);
  }
});

test("the compatible and Messages oracles reject an early or out-of-order tool result", () => {
  for (const [backend, path, body, call, result] of [
    [C, "/v1/chat/completions", { model: "gpt-4o-mini", store: false },
      { role: "assistant", tool_calls: [{ id: "call_weather" }] },
      { role: "tool", tool_call_id: "call_weather", content: "sunny" }],
    [A, "/v1/messages", { model: "claude-sonnet-4-20250514" },
      { role: "assistant", content: [{ type: "tool_use", id: "call_weather" }] },
      { role: "user", content: [{ type: "tool_result", tool_use_id: "call_weather", content: "sunny" }] }],
  ] as const) {
    const row = nodeContract("chat-tool-continuation", backend);
    const request = (...history: object[]) => nativeRequest(path, {
      ...body, tools: [{ name: "weather" }], messages: [{ role: "user", content: "hello" }, ...history],
    });
    row.checkRequests([request(), request(call, result)]);
    assert.throws(() => row.checkRequests([request(result), request(call, result)]), /no result on first turn/);
    assert.throws(() => row.checkRequests([request(), request(result, call)]), /call precedes result/);
  }
});

test("the Node SDK capture retains a trailing empty-choice chunk without usage", async () => {
  const leg = { provider: "openai-compatible", model: "legacy", id: "legacy-response" } as const;
  const key = "synthetic-frontend-key";
  const reply = nativeReply(leg, "tool", true);
  const noUsage = { id: leg.id, model: leg.model, object: "chat.completion.chunk", created: 1, choices: [] };
  const backend = await startNativeScript({ legs: [leg], key, alias: "chat", replies: [
    nativeReply(leg, "text", true), { ...reply, body: reply.body.replace("data: [DONE]", `data: ${JSON.stringify(noUsage)}\n\ndata: [DONE]`) },
  ] });
  try {
    const { providers } = parse(backend.catalog);
    const capture = await nodeCapture(`${providers.replay0.baseURL}/`, key, "chat-tool-stream");
    assert.throws(() => nodeContract("chat-tool-stream", C).checkOutcome(capture), /SDK last empty-choice usage/);
  } finally {
    await backend.close();
  }
  assert.deepEqual(backend.session.errors, []);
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
    method: "POST", path: "/v1/responses", headers: {}, body: { model: "gpt-4o-mini", store: false, input, tools: [{ name: "weather" }] },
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
