import assert from "node:assert/strict";
import { jsonReply, sseReply, type NativeReply } from "./gateway-inbound-native.mts";

export type Dialect = "openai" | "openai-compatible" | "anthropic";
export interface Target {
  provider: Dialect;
  model: string;
  id: string;
  created?: number;
  providerName?: string;
  useMaxCompletionTokens?: boolean;
}

export type ReplyKind = "text" | "tool" | "json" | "invalid-json" | "fragmented-tool" | "partial-tool" | "empty-tool" | "empty-text";
export const callID = "call_weather";
export const toolName = "weather";
export const callArguments = '{"city":"Rio"}';
export const toolResult = "sunny";

export function checkNativeWeatherTool(body: unknown, expected: boolean) {
  const { tools } = body as { tools?: { name?: string; function?: { name?: string } }[] };
  if (expected) {
    assert.equal(tools?.length, 1, "one native tool definition");
    assert.equal(tools[0].function?.name ?? tools[0].name, toolName, "native tool name");
  } else {
    assert.equal(tools?.length ?? 0, 0, "no tools on plain native turn");
  }
}

const completionUsage = { prompt_tokens: 3, completion_tokens: 2, total_tokens: 5 };
const responsesUsage = { input_tokens: 3, input_tokens_details: { cached_tokens: 1 }, output_tokens: 2,
  output_tokens_details: { reasoning_tokens: 1 }, total_tokens: 5 };
const messageUsage = { input_tokens: 3, output_tokens: 2 };
const openAIText = (text: string) => ({ id: "msg_test", type: "message", role: "assistant", status: "completed",
  content: [{ type: "output_text", text, annotations: [], logprobs: [] }] });
const data = (event: unknown) => `data: ${JSON.stringify(event)}\n\n`;
const namedEvents = (events: { type: string }[]) => events.map(event => `event: ${event.type}\n${data(event)}`).join("");

export type ChatReply = NativeReply & { toolRequest?: "call" | "continuation" | "none" };

export function nativeReply(target: Target, kind: ReplyKind = "text", stream = false, leg = 0, continuation = false): ChatReply {
  return { ...wireReply(target, kind, stream, leg),
    toolRequest: continuation ? "continuation" : kind.endsWith("tool") ? "call" : "none" };
}

function wireReply(target: Target, kind: ReplyKind, stream: boolean, leg: number) {
  const tool = kind.endsWith("tool");
  const args = kind === "empty-tool" ? "{}" : kind === "partial-tool" ? '{"city":' : callArguments;
  const fragments = kind === "fragmented-tool" ? ['{"city":', '"Rio"}'] : [args];
  const text = kind === "empty-text" ? "" : kind === "json" ? '{"answer":"yes"}' : kind === "invalid-json" ? '{"answer":7}' : "hello";
  const { id, model, created = 1 } = target;
  switch (target.provider) {
    case "openai": {
      const item = tool ? { id: "fc_test", type: "function_call", call_id: callID,
        name: toolName, arguments: args, status: "completed" } : openAIText(text);
      const base = { id, model, created_at: created, object: "response" };
      const response = { ...base, status: "completed", output: [item], usage: responsesUsage };
      if (!stream) return jsonReply(response, leg);
      const events = [
        { type: "response.created", response: { ...base, status: "in_progress", output: [] } },
        { type: "response.output_item.added", output_index: 0, item: tool ? { ...item, arguments: "" } : { ...item, content: [] } },
        ...(tool ? [
          ...fragments.map(delta => ({ type: "response.function_call_arguments.delta", item_id: item.id, output_index: 0, delta })),
          { type: "response.function_call_arguments.done", item_id: item.id, output_index: 0, arguments: args },
        ] : [{ type: "response.output_text.delta", item_id: item.id, output_index: 0, content_index: 0, delta: text, logprobs: [] }]),
        { type: "response.output_item.done", output_index: 0, item }, { type: "response.completed", response },
      ];
      return sseReply(namedEvents(events.map((event, sequence_number) => ({ ...event, sequence_number }))), leg);
    }
    case "openai-compatible": {
      const base = { id, model, created };
      const call = { id: callID, type: "function", function: { name: toolName, arguments: args } };
      const finish_reason = kind === "partial-tool" ? "length" : tool ? "tool_calls" : "stop";
      const message = tool ? { role: "assistant", content: null, tool_calls: [call] } : { role: "assistant", content: text };
      if (!stream) return jsonReply({ ...base, object: "chat.completion", choices: [{ index: 0, finish_reason, message }], usage: completionUsage }, leg);
      const chunk = { ...base, object: "chat.completion.chunk" };
      const choices = [
        { index: 0, delta: tool ? { tool_calls: [{ ...call, index: 0 }] } : { content: text }, finish_reason: null },
        { index: 0, delta: {}, finish_reason },
      ];
      return sseReply(choices.map(choice => data({ ...chunk, choices: [choice] })).join("") +
        data({ ...chunk, choices: [], usage: completionUsage }) + "data: [DONE]\n\n", leg);
    }
    case "anthropic": {
      const block = tool ? { type: "tool_use", id: callID, name: toolName, input: {} } : { type: "text", text: "" };
      const content = tool ? { ...block, input: JSON.parse(args) } : { ...block, text };
      const stop_reason = tool ? "tool_use" : "end_turn";
      const message = { id, model, type: "message", role: "assistant", content: [content], stop_reason, stop_sequence: null, usage: messageUsage };
      if (!stream) return jsonReply(message, leg);
      const events = [
        { type: "message_start", message: { ...message, content: [], stop_reason: null, usage: { input_tokens: 3, output_tokens: 0 } } },
        { type: "content_block_start", index: 0, content_block: block },
        ...(kind === "empty-tool" ? [] : [{ type: "content_block_delta", index: 0,
          delta: tool ? { type: "input_json_delta", partial_json: args } : { type: "text_delta", text } }]),
        { type: "content_block_stop", index: 0 },
        { type: "message_delta", delta: { stop_reason, stop_sequence: null }, usage: { output_tokens: 2 } },
        { type: "message_stop" },
      ];
      return sseReply(namedEvents(events), leg);
    }
  }
}
