import assert from "node:assert/strict";
import { parse, stringify } from "yaml";
import type { RequestSnapshot } from "./common.mts";
import type { InboundScenario } from "./gateway-inbound-scenarios.mts";
import { checkNativeWeatherTool, nativeReply, type Target } from "./gateway-chat-native.mts";
import { jsonReply, startNativeScript, type NativeReply } from "./gateway-inbound-native.mts";
import { checkMode, checkNoToolResult } from "./gateway-chat-protocol.mts";
import type { ProtocolCapture } from "./gateway-chat-outcome.mts";

export const privateFailureMarker = "private-upstream-secret";
const R: Target = { provider: "openai", model: "gpt-4.1", id: "resp_platform" };
const nodeR: Target = { ...R, model: "gpt-4o-mini" };
const C: Target = { provider: "openai-compatible", providerName: "custom-vendor", model: "gpt-4o-mini", id: "chat_platform" };
const A: Target = { provider: "anthropic", model: "claude-sonnet-4-20250514", id: "msg_platform" };
const haiku: Target = { ...A, model: "claude-3-5-haiku-20241022", id: "msg_fallback" };
const stack: Target = { ...R, model: "gpt-4o" };
const backend = { openai: "openai-responses", "openai-compatible": "openai-chat-completions", anthropic: "anthropic-messages" };
const go = "openai-go", node = "openai-node";

interface PlatformCapture extends ProtocolCapture {
  firstText?: string;
  heldBeforeAbort?: boolean;
  aborted?: boolean;
  disconnected?: boolean;
  deadlineError?: boolean;
  contextLive?: boolean;
  elapsedMs?: number;
  saveStatus?: number;
  mintStatus?: number;
  probes?: { status: number; private: boolean }[];
  attemptsBeforeAllowed?: number;
}

function outcome(value: unknown, count: number) {
  const capture = value as PlatformCapture;
  assert.equal(capture.completed, true, "platform driver completed");
  assert.equal(capture.error, undefined, "unexpected platform driver error");
  assert.equal(capture.turns.length, count, "SDK result count");
  return capture;
}

function checkAttempts(requests: RequestSnapshot[], expected: readonly (readonly [Target, boolean])[]) {
  assert.equal(requests.length, expected.length, "native request count");
  for (const [i, request] of requests.entries()) {
    const [target, stream] = expected[i];
    const body = request.body as Record<string, unknown>;
    assert.equal(body.model, target.model, `native model on attempt ${i + 1}`);
    checkMode(body, stream, i);
    if (target.provider !== "anthropic") assert.equal(body.store, false, `native storage on attempt ${i + 1}`);
  }
}

function checkDisconnect(value: unknown, requireDownstreamAbort = false) {
  const observed = value as { held: boolean; prematureDisconnect: boolean; downstreamAbortObserved: boolean };
  assert.equal(observed?.held, true, "native response was not held open");
  if (requireDownstreamAbort) assert.equal(observed.downstreamAbortObserved, true, "test host did not observe the downstream abort while native was open");
  assert.equal(observed.prematureDisconnect, true, "native did not observe premature disconnect before teardown");
}

function throughContent(target: Target): NativeReply {
  const reply = nativeReply(target, "text", true);
  const count = target.provider === "openai-compatible" ? 1 : 3;
  return { ...reply, body: reply.body.split("\n\n").slice(0, count).join("\n\n") + "\n\n" };
}

function row(id: string, driver: typeof go | typeof node, target: Target,
  overrides: Pick<InboundScenario, "checkOutcome" | "checkRequests" | "prepareBackend" | "topology" | "catalog">,
  fallback?: Target,
): InboundScenario {
  return { id, drivers: [driver], inboundAPI: "openai-chat-completions", source: "synthetic", host: "platform-test-host",
    nativeBackend: backend[target.provider] + (fallback ? `-to-${backend[fallback.provider]}` : ""),
    provider: target.provider, model: target.model, alias: "chat", prompt: "hello", ...overrides } as InboundScenario;
}

const cancellation = ([ [go, R], [node, nodeR], [node, C] ] as const).map(([driver, target]) => row("chat-cancellation", driver, target, {
  prepareBackend: key => startNativeScript({ key, legs: [target], alias: "chat", replies: [
    { ...throughContent(target), hold: "after-content" }, ...(driver === node ? [nativeReply(target)] : []),
  ] }),
  checkRequests(requests, native) {
    checkAttempts(requests, [[target, true], ...(driver === node ? [[target, false] as const] : [])]);
    checkDisconnect(native, true);
  },
  checkOutcome(value) {
    const capture = outcome(value, driver === node ? 1 : 0);
    assert.equal(capture.firstText, "hello", "first SDK text from uncompleted stream");
    assert.equal(capture.heldBeforeAbort, true, "native response still open after SDK receives text");
    assert.equal(capture.aborted, true, "explicit SDK abort");
    assert.equal(capture.disconnected, true, "SDK waited for native disconnect before continuation or teardown");
    if (driver === node) {
      assert.equal(capture.turns[0].error, undefined, "SDK unary recovers after abort");
      assert.equal(capture.turns[0].text, "hello");
    }
  },
}));

const deadline = row("chat-host-deadline", go, R, {
  prepareBackend: key => startNativeScript({ key, legs: [R], alias: "chat", replies: [{ ...nativeReply(R), hold: "before-headers" }] }),
  checkRequests(requests, native) { checkAttempts(requests, [[R, false]]); checkDisconnect(native); },
  checkOutcome(value) {
    const capture = outcome(value, 1);
    assert.equal(capture.deadlineError, true, "SDK received host deadline failure");
    assert.equal(capture.contextLive, true, "client deadline did not trigger the failure");
    assert.equal(capture.turns[0].status, 504, "SDK observes the host deadline status");
    assert.ok(capture.elapsedMs && capture.elapsedMs >= 9_000 && capture.elapsedMs < 12_000, "held request ends at the 10s host deadline");
    assert.equal(capture.disconnected, true, "native disconnect was reported within 1s");
  },
});

const auth = row("chat-auth-route-safe-failure", go, R, {
  prepareBackend: key => startNativeScript({ key, legs: [R], alias: "chat", replies: [
    jsonReply({ error: { message: privateFailureMarker, type: "server_error" } }, 0, 503),
  ] }),
  checkRequests: requests => checkAttempts(requests, [[R, false]]),
  checkOutcome(value) {
    const capture = outcome(value, 3);
    assert.deepEqual(capture.turns.map(t => t.status), [401, 404, 503], "typed SDK error statuses");
    assert.equal(capture.attemptsBeforeAllowed, 0, "rejected auth and route probes never reach native");
    assert.equal(capture.turns[2].private, false, "no upstream error text in SDK error");
    assert.equal(capture.probes?.length, 4, "raw GET probes");
    for (const probe of capture.probes!) {
      assert.ok(probe.status >= 400 && probe.status < 500, "route or method is refused with a client error");
      assert.equal(probe.private, false, "no private text in raw route rejection");
    }
    assert.deepEqual(capture.probes!.slice(2).map(probe => probe.status), [404, 405], "authenticated probes reach route and method resolution");
  },
});

const cloud = row("chat-cloud-access", go, R, {
  topology: "cloud",
  prepareBackend: key => startNativeScript({ key, legs: [R], alias: "chat", replies: [nativeReply(R)] }),
  checkRequests: requests => checkAttempts(requests, [[R, false]]),
  checkOutcome(value) {
    const capture = outcome(value, 2);
    assert.equal(capture.turns[0].status, 400, "namespace service account denied");
    assert.equal(capture.attemptsBeforeAllowed, 0, "denied namespace caller never reaches native");
    assert.equal(capture.mintStatus, 200, "host minted internal service token");
    assert.equal(capture.turns[1].error, undefined, "internal service accepted");
    assert.equal(capture.turns[1].text, "hello");
  },
});

const preOutput = row("chat-pre-output-fallback", node, A, {
  prepareBackend: key => startNativeScript({ key, legs: [A, haiku], alias: "chat", topology: "shared-provider", replies: [
    jsonReply({ type: "error", error: { type: "overloaded_error", message: "synthetic retryable" } }, 0, 503),
    nativeReply(haiku, "text", false, 1), nativeReply(A, "tool"),
  ] }),
  checkRequests(requests) {
    checkAttempts(requests, [[A, false], [haiku, false], [A, false]]);
    requests.forEach(({ body }, i) => checkNativeWeatherTool(body, i === 2));
    checkNoToolResult("anthropic", requests[2].body as Record<string, unknown>);
  },
  checkOutcome(value) {
    const { turns: [recovered, tool] } = outcome(value, 2);
    assert.equal(recovered.error, undefined);
    assert.equal(recovered.model, haiku.model);
    assert.equal(recovered.text, "hello");
    assert.equal(tool.error, undefined);
    assert.deepEqual(tool.finishes, ["tool_calls"]);
  },
}, haiku);

export const postOutput = row("chat-post-output-no-replay", node, A, {
  prepareBackend: key => startNativeScript({ key, legs: [A, haiku], alias: "chat", topology: "shared-provider", replies: [throughContent(A)] }),
  checkRequests: requests => checkAttempts(requests, [[A, true]]),
  checkOutcome(value) {
    const { turns: [stream] } = outcome(value, 1);
    assert.equal(stream.iterationError, true, "SDK rejects during iteration after public text");
    assert.equal(stream.text, "hello", "visible output once");
    assert.deepEqual(stream.finishes, [], "truncation did not become a success terminal");
  },
}, haiku);

const catalogs = (["self-hosted", "cloud"] as const).map(topology => row(`chat-catalog-${topology}`, go, R, {
  topology, catalog: true,
  prepareBackend: async (key, catalogKey) => {
    assert.ok(catalogKey && catalogKey !== key, "catalog and operator secrets are independent");
    const session = await startNativeScript({ key, alias: "chat", legs: [
      { ...stack, key: catalogKey, role: "catalog" }, { ...R, role: "operator" },
    ], replies: [nativeReply(stack), nativeReply(stack, "text", true), ...(topology === "self-hosted" ? [nativeReply(R, "text", false, 1)] : [])] });
    const { providers: { replay1 } } = parse(session.catalog);
    return { ...session, catalog: stringify({ providers: { operator: replay1 },
      models: { "public/chat": { name: "Chat", primary: { provider: "operator", model: R.model }, aliases: ["chat"] } } }) };
  },
  checkRequests(requests, native) {
    checkAttempts(requests, [[stack, false], [stack, true], ...(topology === "self-hosted" ? [[R, false] as const] : [])]);
    assert.deepEqual((native as { roles: string[] }).roles, topology === "self-hosted" ? ["catalog", "catalog", "operator"] : ["catalog", "catalog"],
      "no operator requests on catalog calls; namespace alone can reach operator in self-hosted mode");
  },
  checkOutcome(value) {
    const capture = outcome(value, 3);
    assert.equal(capture.saveStatus, 201, "catalog stored through mounted host APIs");
    const [unary, stream, namespace] = capture.turns;
    for (const turn of [unary, stream]) {
      assert.equal(turn.error, undefined);
      assert.equal(turn.private, false, "catalog key absent in unredacted client response");
      assert.equal(turn.choices, 1);
      assert.equal(turn.text, "hello");
    }
    assert.equal(unary.model, stack.model);
    assert.ok(stream.chunks?.length && stream.chunks.every(chunk => chunk.model === stack.model), "catalog model on every chunk");
    assert.deepEqual(stream.finishes, ["stop"]);
    assert.deepEqual(stream.usage, [5]);
    if (topology === "cloud") assert.equal(namespace.status, 400, "cloud namespace rejects the service account");
    else {
      assert.equal(namespace.error, undefined);
      assert.equal(namespace.model, R.model);
    }
  },
}));

export const chatPlatformScenarios = [...cancellation, deadline, auth, cloud, preOutput, postOutput, ...catalogs];
