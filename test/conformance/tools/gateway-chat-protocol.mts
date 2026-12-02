import assert from "node:assert/strict";
import type { RequestSnapshot } from "./common.mts";
import type { InboundScenario } from "./gateway-inbound-scenarios.mts";
import { jsonReply, startNativeScript } from "./gateway-inbound-native.mts";

export const continuationScenario = "chat-tool-continuation";
export const continuationRow = `inbound/${continuationScenario}/openai-responses/openai-node`;
const callID = "call_weather";
const toolName = "weather";
const callArguments = '{"city":"Rio"}';
const toolResult = "sunny";

export interface ContinuationCapture {
  completed: boolean;
  error?: string;
  continuation?: { finish: string; id: string; name: string; arguments: string; text?: string };
}

function responsesResult(model: string, output: object[]) {
  return {
    id: "resp_private", object: "response", created_at: 1, status: "completed", model, output,
    usage: { input_tokens: 3, input_tokens_details: { cached_tokens: 1 }, output_tokens: 2,
      output_tokens_details: { reasoning_tokens: 1 }, total_tokens: 5 },
  };
}

function responsesText(text: string) {
  return { id: "msg_test", type: "message", role: "assistant", status: "completed",
    content: [{ type: "output_text", text, annotations: [], logprobs: [] }] };
}

function checkResponsesContinuation(requests: RequestSnapshot[]) {
  assert.equal(requests.length, 2, "native continuation request count");
  const [first, next] = requests.map(request => {
    assert.equal(request.path, "/v1/responses", "native Responses path");
    const body = request.body as Record<string, unknown>;
    assert.equal(body.model, "gpt-4o-mini", "native Responses model");
    assert.equal(body.store, false, "native Responses storage flag");
    assert.ok(Array.isArray(body.input), "native Responses input");
    return body.input as Record<string, unknown>[];
  });
  assert.ok(!first.some(item => item.type === "function_call_output"), "no result on first turn");
  const calls = next.filter(item => item.type === "function_call");
  const results = next.filter(item => item.type === "function_call_output");
  assert.equal(calls.length, 1, "native continued call count");
  assert.equal(results.length, 1, "native result count");
  assert.ok(next.indexOf(calls[0]) < next.indexOf(results[0]), "native call precedes result");
  assert.equal(calls[0].call_id, callID, "native continued call ID");
  assert.equal(calls[0].name, toolName, "native continued call name");
  assert.deepEqual(JSON.parse(String(calls[0].arguments)), JSON.parse(callArguments), "native continued call arguments");
  assert.equal(results[0].call_id, calls[0].call_id, "native tool-result call ID");
  assert.equal(results[0].output, toolResult, "native continued result");
}

export const nodeResponsesContinuation = {
  id: continuationScenario,
  inboundAPI: "openai-chat-completions", nativeBackend: "openai-responses", provider: "openai",
  source: "synthetic", host: "platform-test-host", model: "gpt-4o-mini", alias: "chat", prompt: "hello",
  drivers: ["openai-node"],
  prepareBackend(key) {
    return startNativeScript({ legs: [{ provider: "openai", model: this.model }], key, alias: this.alias, replies: [
      jsonReply(responsesResult(this.model, [{ id: "fc_test", type: "function_call", call_id: callID,
        name: toolName, arguments: callArguments, status: "completed" }])),
      jsonReply(responsesResult(this.model, [responsesText("hello")])),
    ] });
  },
  checkRequests: checkResponsesContinuation,
  checkOutcome(capture) {
    const { completed, error, continuation } = capture as ContinuationCapture;
    assert.ok(!error, error);
    assert.equal(completed, true, "SDK completed continuation");
    assert.ok(continuation, "SDK continuation capture");
    assert.equal(continuation.finish, "tool_calls", "SDK first-turn finish");
    assert.equal(continuation.id, callID, "SDK returned call ID");
    assert.equal(continuation.name, toolName, "SDK returned tool name");
    assert.deepEqual(JSON.parse(continuation.arguments), JSON.parse(callArguments), "SDK returned arguments");
    assert.equal(continuation.text, "hello", "SDK second-turn text");
  },
} satisfies InboundScenario;

export const chatProtocolScenarios = [nodeResponsesContinuation];
