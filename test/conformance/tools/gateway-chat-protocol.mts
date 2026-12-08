import assert from "node:assert/strict";
import type { RequestSnapshot } from "./common.mts";
import type { InboundScenario } from "./gateway-inbound-scenarios.mts";
import { callArguments, callID, checkNativeWeatherTool, nativeReply, toolName, toolResult, type ChatReply, type Dialect, type ReplyKind, type Target } from "./gateway-chat-native.mts";
import { jsonReply, startNativeScript, type NativeTopology } from "./gateway-inbound-native.mts";
import { tokenLimitScenario, tokenLimits, type ChatTurn, type ChatTool, type ProtocolCapture } from "./gateway-chat-outcome.mts";

export const continuationScenario = "chat-tool-continuation";
export const continuationRow = `inbound/${continuationScenario}/openai-responses/openai-node`;

export interface ContinuationCapture {
  completed: boolean;
  error?: string;
  continuation?: ChatTool & { finish: string; text?: string };
}

type Driver = InboundScenario["drivers"][number];
const go: Driver = "openai-go";
const node: Driver = "openai-node";
const R: Target = { provider: "openai", model: "gpt-4.1", id: "resp_private", created: 1 };
const nodeR: Target = { ...R, model: "gpt-4o-mini" };
const C: Target = { provider: "openai-compatible", model: "gpt-4o-mini", id: "private", created: 1, providerName: "custom-vendor" };
const A: Target = { provider: "anthropic", model: "claude-sonnet-4-20250514", id: "msg_private" };
const goC: Target = { ...C, model: "new-custom-model", id: "compatible-native", created: 123, providerName: "openai" };
const goA: Target = { ...A, id: "msg_native" };
const nodeTargets = [nodeR, C, A];
const directTargets = [[go, R], ...nodeTargets.map(target => [node, target] as const)] as const;
const warningTargets = [[go, R], [node, A]] as const;
const backendName: Record<Dialect, string> = { openai: "openai-responses", "openai-compatible": "openai-chat-completions", anthropic: "anthropic-messages" };
const weatherArgs = JSON.parse(callArguments);

function row(id: string, driver: Driver, legs: [Target, ...Target[]], replies: ChatReply[],
  checkOutcome: (capture: unknown) => void, checkNative?: (requests: RequestSnapshot[]) => void, topology?: NativeTopology): InboundScenario {
  return {
    id, drivers: [driver], provider: legs[0].provider, model: legs[0].model, nativeBackend: legs.map(leg => backendName[leg.provider]).join("-to-"),
    host: "platform-test-host", source: "synthetic", inboundAPI: "openai-chat-completions", alias: "chat", prompt: "hello",
    prepareBackend: key => startNativeScript({ legs, replies, key, alias: "chat", topology }),
    checkRequests(requests) {
      assert.equal(requests.length, replies.length, "native request count");
      requests.forEach((request, index) => {
        const reply = replies[index];
        const { provider, model } = legs[reply.leg];
        const body = request.body as Record<string, unknown>;
        assert.equal(body.model, model, `native model on attempt ${index + 1}`);
        if (provider !== "anthropic") assert.equal(body.store, false, `native storage flag on attempt ${index + 1}`);
        if (reply.toolRequest !== undefined) {
          checkMode(body, reply.contentType === "text/event-stream", index);
          const expectedTools = reply.toolRequest !== "none";
          assert.ok(expectedTools ? Array.isArray(body.tools) && body.tools.length > 0
            : body.tools === undefined || (Array.isArray(body.tools) && body.tools.length === 0),
          `native tools ${expectedTools ? "present" : "absent"} on attempt ${index + 1}`);
          if (reply.toolRequest === "call") checkNoToolResult(provider, body);
        }
      });
      checkNative?.(requests);
    },
    checkOutcome,
  };
}

export function checkMode(body: Record<string, unknown>, stream: boolean, index: number) {
  assert.ok(stream ? body.stream === true : !Object.hasOwn(body, "stream") || body.stream === false,
    `native streaming mode on attempt ${index + 1}`);
}

type NativeBlock = { type: string; id?: string; tool_use_id?: string; content?: string | { text: string }[] };
type NativeMessage = { role: string; content?: NativeBlock[] | string; tool_calls?: { id: string }[]; tool_call_id?: string };

export function checkNoToolResult(provider: Dialect, body: Record<string, unknown>) {
  const input = provider === "openai" ? body.input : body.messages;
  assert.ok(Array.isArray(input), "native first-turn input");
  if (provider === "openai") {
    assert.ok(!input.some((item: NativeBlock) => item.type === "function_call_output"), "no result on first turn");
  } else {
    assert.ok(!input.some((message: NativeMessage) => message.role === "tool" ||
      (Array.isArray(message.content) && message.content.some(block => block.type === "tool_result"))), "no result on first turn");
  }
}

function turns(capture: unknown, count: number) {
  const value = capture as ProtocolCapture;
  assert.ok(!value.error, value.error);
  assert.equal(value.completed, true, "SDK completed scenario");
  assert.equal(value.turns.length, count, "SDK turn count");
  return value.turns;
}

function success(turn: ChatTurn, checks: Partial<ChatTurn> = {}) {
  assert.ok(!turn.error, turn.error);
  assert.equal(turn.choices, 1, "SDK choice count");
  for (const [key, value] of Object.entries(checks)) {
    assert.deepEqual(turn[key as keyof ChatTurn], value, `SDK ${key}`);
  }
}

function tool(turn: ChatTurn, finish?: string) {
  success(turn, finish ? { finishes: [finish] } : {});
  assert.equal(turn.tools?.length, 1, "SDK tool count");
  const call = turn.tools![0];
  assert.equal(call.id, callID, "SDK tool ID");
  assert.equal(call.name, toolName, "SDK tool name");
  return call;
}

function typedError(turn: ChatTurn, status: number) {
  assert.ok(turn.error, "expected SDK error");
  assert.equal(turn.status, status, "typed SDK HTTP error status");
}

function chunkIdentity(turn: ChatTurn, target: Target, fields: ("id" | "model" | "created")[]) {
  assert.ok(turn.chunks?.length, "SDK saw chunks");
  for (const chunk of turn.chunks) {
    for (const field of fields) assert.equal(chunk[field], target[field], `SDK chunk ${field}`);
  }
}

function checkResponsesLink(body: unknown) {
  const { input } = body as { input: { type?: string; call_id?: string; name?: string; arguments?: string; output?: string }[] };
  assert.ok(Array.isArray(input), "native Responses input");
  const calls = input.filter(item => item.type === "function_call");
  const results = input.filter(item => item.type === "function_call_output");
  assert.equal(calls.length, 1, "native continued call count");
  assert.equal(results.length, 1, "native result count");
  assert.ok(input.indexOf(calls[0]) < input.indexOf(results[0]), "native call precedes result");
  assert.equal(calls[0].call_id, callID, "native continued call ID");
  assert.equal(calls[0].name, toolName, "native continued call name");
  assert.ok(calls[0].arguments, "native continued call arguments exist");
  assert.deepEqual(JSON.parse(calls[0].arguments), weatherArgs, "native continued call arguments");
  assert.equal(results[0].call_id, calls[0].call_id, "native tool-result call ID");
  assert.equal(results[0].output, toolResult, "native continued result");
}

function checkMessagesLink(provider: "openai-compatible" | "anthropic", body: unknown) {
  const { messages } = body as { messages: NativeMessage[] };
  if (provider === "openai-compatible") {
    const calls = messages.flatMap((message, index) => message.role === "assistant"
      ? (message.tool_calls ?? []).map(call => ({ ...call, index })) : []);
    const results = messages.filter(message => message.role === "tool");
    assert.equal(calls.length, 1, "native Chat continued call count");
    assert.equal(results.length, 1, "native Chat result count");
    assert.ok(calls[0].index < messages.indexOf(results[0]), "native Chat call precedes result");
    assert.equal(calls[0].id, callID, "native Chat continued call ID");
    assert.equal(results[0].tool_call_id, calls[0].id, "native Chat result ID");
    assert.equal(results[0].content, toolResult, "native Chat result content");
  } else {
    const blocks = (role: string, type: string) => messages.flatMap((message, index) =>
      message.role === role && Array.isArray(message.content)
        ? message.content.filter(block => block.type === type).map(block => ({ ...block, index })) : []);
    const calls = blocks("assistant", "tool_use");
    const results = blocks("user", "tool_result");
    assert.equal(calls.length, 1, "native Messages continued call count");
    assert.equal(results.length, 1, "native Messages result count");
    assert.ok(calls[0].index < results[0].index, "native Messages call precedes result");
    assert.equal(calls[0].id, callID, "native Messages continued call ID");
    assert.equal(results[0].tool_use_id, calls[0].id, "native Messages result ID");
    const { content } = results[0];
    assert.equal(typeof content === "string" ? content : content?.map(block => block.text).join(""), toolResult, "native Messages result content");
  }
}

function continuation(driver: Driver, target: Target) {
  return row(continuationScenario, driver, [target], [nativeReply(target, "tool"), nativeReply(target, "text", false, 0, true)], capture => {
    if (driver === go) {
      const [first, next] = turns(capture, 2);
      assert.deepEqual(JSON.parse(tool(first, "tool_calls").arguments), weatherArgs);
      success(next, { text: "hello" });
    } else {
      const { completed, error, continuation } = capture as ContinuationCapture;
      assert.ok(!error, error);
      assert.equal(completed, true, "SDK completed continuation");
      assert.ok(continuation, "SDK continuation capture");
      assert.equal(continuation.finish, "tool_calls", "SDK first-turn finish");
      assert.equal(continuation.id, callID, "SDK returned call ID");
      assert.equal(continuation.name, toolName, "SDK returned tool name");
      assert.deepEqual(JSON.parse(continuation.arguments), weatherArgs, "SDK returned arguments");
      assert.equal(continuation.text, "hello", "SDK second-turn text");
    }
  }, ([first, next]) => {
    checkNativeWeatherTool(first.body, true);
    checkNativeWeatherTool(next.body, true);
    if (target.provider === "openai") {
      const body = first.body as { tools: { strict: boolean }[] };
      if (driver === go) assert.equal(body.tools[0].strict, false, "native tool strict default");
      checkResponsesLink(next.body);
    } else {
      checkMessagesLink(target.provider, next.body);
    }
  });
}

export const nodeResponsesContinuation = continuation(node, nodeR);

const unaryRows = directTargets.map(([driver, target]) => row("chat-unary-identity", driver, [target], [nativeReply(target)], capture => {
  const [turn] = turns(capture, 1);
  success(turn, { id: target.id, model: target.model, usage: [5], text: "hello", ...(driver === go ? { created: 1 } : { private: false }) });
}));

const warningRows = warningTargets.map(([driver, target]) => row("chat-warnings", driver, [target], [nativeReply(target), nativeReply(target, "text", true)], capture => {
  const [unary, stream] = turns(capture, 2);
  success(unary);
  success(stream);
  if (driver === go) {
    assert.equal(unary.warnings?.[0]?.feature, "seed", "first SDK unary warning");
    assert.ok(stream.chunks?.some(chunk => chunk.warnings), "SDK streaming warning extension survives decoding");
  } else {
    assert.ok(unary.warnings?.some(warning => warning.type === "unsupported" && warning.feature === "seed"), "SDK unary seed warning");
    chunkIdentity(stream, target, ["id", "model"]);
    assert.ok(stream.chunks?.some(chunk => chunk.warnings?.some(warning => warning.feature === "seed")), "SDK chunk seed warning");
  }
}));

const rawDefaults = [false, true].flatMap(stream => [null, false, true].flatMap(strict => [null, false].map(store => ({ stream, strict, store }))));
const defaultsRow = row("chat-semantic-defaults", go, [R], rawDefaults.map(({ stream }) => nativeReply(R, "tool", stream)), capture => {
  const values = turns(capture, rawDefaults.length + 1);
  rawDefaults.forEach(({ stream, strict, store }, index) => {
    assert.equal(values[index].status, 200, `raw status for stream=${stream}, strict=${strict}, store=${store}`);
    if (stream) assert.equal(values[index].done, true, "raw stream [DONE]");
  });
  typedError(values.at(-1)!, 400);
}, requests => requests.forEach(({ body }, index) => {
  const { stream, strict } = rawDefaults[index];
  const request = body as { stream?: boolean; tools: { strict: boolean }[] };
  assert.equal(request.tools[0].strict, strict === true, `native strict default/override (stream=${stream})`);
}));

const streamRows = directTargets.map(([driver, target]) => row("chat-tool-stream", driver, [target], [
  ...(driver === node ? [nativeReply(target, "text", true)] : []), nativeReply(target, driver === go ? "fragmented-tool" : "tool", true),
], capture => {
  const values = turns(capture, driver === node ? 2 : 1);
  if (driver === node) {
    success(values[0], { text: "hello", usage: [5], lastEmptyChoiceUsage: 5 });
    assert.equal(values[0].finishes?.length, 1, "plain SDK stream finish count");
    assert.equal(values[1].finishes?.length, 1, "tool SDK stream finish count");
  }
  const streamed = values.at(-1)!;
  assert.deepEqual(streamed.usage, [5], "SDK stream usage-only totals");
  assert.equal(streamed.lastEmptyChoiceUsage, 5, "SDK last empty-choice usage");
  assert.deepEqual(JSON.parse(tool(streamed).arguments), weatherArgs, "SDK assembled arguments");
}, requests => requests.forEach(({ body }, i) => {
  checkNativeWeatherTool(body, i === requests.length - 1);
})));

const partialRow = row("chat-partial-and-empty", node, [C], [nativeReply(C, "partial-tool"), nativeReply(C, "partial-tool", true), nativeReply(C, "empty-text")], capture => {
  const [partial, partialStream, empty] = turns(capture, 3);
  assert.equal(tool(partial, "length").arguments, '{"city":', "partial unary arguments");
  assert.equal(tool(partialStream, "length").arguments, '{"city":', "partial streamed arguments");
  success(empty, { text: "", finishes: ["stop"] });
}, requests => requests.forEach(({ body }, i) => checkNativeWeatherTool(body, i < 2)));

const emptyArgsRow = row("chat-empty-tool-args", node, [A], [nativeReply(A, "empty-tool", true)], capture => {
  const [turn] = turns(capture, 1);
  success(turn, { fragments: ["{}"], finishes: ["tool_calls"] });
}, ([{ body }]) => checkNativeWeatherTool(body, true));

const refusalRows = nodeTargets.map(target => row("chat-multiple-choices-refused", node, [target], [], capture => typedError(turns(capture, 1)[0], 400)));

function checkFormat(body: unknown, provider: Dialect, strict: boolean) {
  type Format = { name?: string; strict?: boolean };
  const request = body as { text?: { format?: Format }; response_format?: unknown };
  if (provider === "openai-compatible") {
    assert.deepEqual(request.response_format, { type: "json_object" }, "native compatible format without schema opt-in");
    return;
  }
  const format = request.text?.format;
  assert.equal(format?.name, "answer", "native format name");
  assert.equal(format.strict, strict, "native format strictness");
}

const structuredRows = ([[go, R], [node, nodeR], [node, C]] as const).map(([driver, target]) => row("chat-structured", driver, [target],
  Array.from({ length: driver === go ? 3 : 2 }, () => nativeReply(target, "json")), capture => {
    const values = turns(capture, driver === go ? 3 : 2);
    for (const value of driver === go ? values : values.slice(0, 1)) {
      success(value);
      assert.deepEqual(JSON.parse(value.text!), { answer: "yes" }, "SDK structured text");
    }
    if (driver === node) assert.deepEqual(values[1].parsed, { answer: "yes" }, "Node Zod structured projection");
    if (target.provider === "openai-compatible") {
      for (const value of values) {
        assert.ok(value.warnings?.some(warning => warning.type === "unsupported" && warning.feature === "responseFormat"),
          "compatible SDK reports omitted native response schema");
      }
    }
  }, requests => requests.forEach(({ body }, index) => checkFormat(body, target.provider, driver === node || index === 2)),
));

const invalidRow = row("chat-structured-invalid", go, [R], [nativeReply(R, "invalid-json"), nativeReply(R, "invalid-json", true)], capture => {
  const [unary, stream] = turns(capture, 2);
  typedError(unary, 502);
  assert.ok(stream.iterationError, "SDK stream reports invalid structured output during iteration");
}, requests => requests.forEach(({ body }) => checkFormat(body, "openai", true)));

const reasoning = { ...R, model: "o3-mini" };
const reasoningRow = row("chat-reasoning", go, [reasoning], [nativeReply(reasoning)], capture => success(turns(capture, 1)[0], { text: "hello" }), ([{ body }]) => {
  assert.equal((body as { reasoning?: { effort: string } }).reasoning?.effort, "high", "native reasoning effort");
});

function fallback(driver: Driver, target: Target) {
  const goAnthropic = driver === go && target.provider === "anthropic";
  const modes: [ReplyKind, boolean, boolean?][] = goAnthropic
    ? [["text", false], ["text", true], ["tool", false], ["text", false, true], ["tool", true]]
    : [["tool", false], ["tool", true]];
  const replies = modes.flatMap(([kind, stream, continuation]) => [
    jsonReply({ error: { type: "server_error", message: "retry" } }, 0, 503),
    nativeReply(target, kind, stream, 1, continuation),
  ]);
  return row(goAnthropic ? "chat-parallel-fallback-anthropic" : "chat-parallel-fallback", driver, [R, target], replies, capture => {
    const values = turns(capture, modes.length);
    if (goAnthropic) {
      const [plain, plainStream, called, next, toolStream] = values;
      success(plain, { id: target.id, model: target.model, usage: [5], text: "hello" });
      success(plainStream, { usage: [5], lastEmptyChoiceUsage: 5, text: "hello" });
      chunkIdentity(plainStream, target, ["id"]);
      success(called, { id: target.id, model: target.model, usage: [5] });
      tool(called);
      success(next, { text: "hello" });
      assert.deepEqual(JSON.parse(tool(toolStream).arguments), weatherArgs);
      assert.deepEqual(toolStream.usage, [5]);
      assert.equal(toolStream.lastEmptyChoiceUsage, 5, "SDK last empty-choice usage");
      chunkIdentity(toolStream, target, ["id"]);
    } else if (driver === go) {
      const [unary, stream] = values;
      success(unary, { id: target.id, model: target.model });
      tool(unary);
      tool(stream);
      chunkIdentity(stream, target, ["id", "created"]);
    } else {
      const [unary, stream] = values;
      success(unary, { finishes: ["tool_calls"] });
      success(stream);
      assert.ok(stream.finishes?.includes("tool_calls"), "SDK fallback stream tool finish");
      chunkIdentity(stream, target, ["id"]);
    }
  }, requests => {
    for (const [index, request] of requests.entries()) {
      const body = request.body as Record<string, unknown> & { parallel_tool_calls?: boolean; tool_choice?: { disable_parallel_tool_use: boolean } };
      if (index % 2 === 0) checkMode(body, modes[Math.floor(index / 2)][1], index);
      checkNativeWeatherTool(request.body, !goAnthropic || index >= 4);
      if (goAnthropic && index < 4) continue;
      const provider = index % 2 === 0 ? R.provider : target.provider;
      if (provider === "anthropic") {
        assert.equal(body.tool_choice?.disable_parallel_tool_use, true, "native Messages disable-parallel flag");
      } else {
        assert.equal(body.parallel_tool_calls, false, "native parallel_tool_calls");
        assert.ok(!("parallelToolCalls" in body), "no camel-case parallel-tool alias");
      }
    }
    if (goAnthropic) checkMessagesLink("anthropic", requests[7].body);
  });
}

const tokenLimitPrimary = { provider: "openai-compatible", model: "reasoning", id: "reasoning-response", useMaxCompletionTokens: true } satisfies Target;
const tokenLimitFallback = { ...C, model: "legacy" };
const tokenLimitTurns = tokenLimits.flatMap(([, limit]) => [false, true].map(stream => ({ limit, stream })));

export const nodeCompatibleTokenLimitFallback = row(tokenLimitScenario, node, [tokenLimitPrimary, tokenLimitFallback],
  tokenLimitTurns.flatMap(({ stream }) => [
    jsonReply({ error: { type: "overloaded_error", message: "synthetic retryable" } }, 0, 503),
    nativeReply(tokenLimitFallback, "text", stream, 1),
  ]), capture => {
    turns(capture, tokenLimitTurns.length).forEach(turn => success(turn, { text: "hello" }));
  }, requests => {
    for (const [index, { body }] of requests.entries()) {
      const { limit, stream } = tokenLimitTurns[Math.floor(index / 2)];
      const request = body as Record<string, unknown>;
      const [chosen, opposite] = index % 2 === 0 ? ["max_completion_tokens", "max_tokens"] : ["max_tokens", "max_completion_tokens"];
      checkMode(request, stream, index);
      assert.ok(Object.hasOwn(request, chosen), `native ${chosen} present on attempt ${index + 1}`);
      assert.equal(request[chosen], limit, `native ${chosen} on attempt ${index + 1}`);
      assert.ok(!Object.hasOwn(request, opposite), `native ${opposite} absent on attempt ${index + 1}`);
    }
  }, "shared-endpoint",
);

export const chatProtocolScenarios = [
  ...unaryRows, ...warningRows, defaultsRow, nodeResponsesContinuation, continuation(go, R), continuation(node, C), continuation(node, A),
  ...streamRows, partialRow, emptyArgsRow, ...refusalRows, ...structuredRows, invalidRow, reasoningRow,
  fallback(go, goC), fallback(go, goA), ...nodeTargets.map(target => fallback(node, target)), nodeCompatibleTokenLimitFallback,
];
