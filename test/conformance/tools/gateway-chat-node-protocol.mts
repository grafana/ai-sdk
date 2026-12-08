import OpenAI from "openai";
import { zodResponseFormat } from "openai/helpers/zod";
import { z } from "zod";
import { schema, tokenLimitScenario, tokenLimits, type ChatTurn, type ProtocolCapture, type Warning } from "./gateway-chat-outcome.mts";
import type { DriverInput } from "./gateway-inbound-scenarios.mts";

export const weatherTool = { type: "function", function: {
  name: "weather", parameters: { type: "object", properties: { city: { type: "string" } }, required: ["city"] },
} } as const satisfies OpenAI.Chat.Completions.ChatCompletionTool;

const warnings = (value: object) => (value as { grafana?: { warnings?: Warning[] } }).grafana?.warnings;

export async function runNodeProtocol(client: OpenAI, input: DriverInput): Promise<ProtocolCapture> {
  const result: ProtocolCapture & { firstText?: string; heldBeforeAbort?: boolean; aborted?: boolean; disconnected?: boolean } = { completed: false, turns: [] };
  const base = { model: input.model, messages: [{ role: "user" as const, content: input.prompt }] };
  const signal = AbortSignal.timeout(15_000);
  const tools = [weatherTool];

  async function unary(extra: Partial<OpenAI.Chat.Completions.ChatCompletionCreateParamsNonStreaming> = {}) {
    try {
      const response = await client.chat.completions.create({ ...base, ...extra }, { signal });
      const choice = response.choices[0];
      result.turns.push({ id: response.id, model: response.model, created: response.created, warnings: warnings(response),
        text: choice?.message.content ?? undefined, finishes: choice ? [choice.finish_reason] : [],
        choices: response.choices.length, usage: response.usage ? [response.usage.total_tokens] : [],
        private: JSON.stringify(response).includes(input.backendKey),
        tools: choice?.message.tool_calls?.flatMap(call => call.type === "function" ? [{ id: call.id, ...call.function }] : []),
      });
    } catch (error) {
      result.turns.push({ error: String(error), status: error instanceof OpenAI.APIError ? error.status : undefined });
    }
  }

  async function stream(extra: Partial<OpenAI.Chat.Completions.ChatCompletionCreateParamsStreaming> = {}) {
    const turn: Required<Pick<ChatTurn, "text" | "finishes" | "usage" | "choices" | "chunks" | "fragments">> & ChatTurn = {
      text: "", finishes: [], usage: [], choices: 0, chunks: [], fragments: [],
    };
    result.turns.push(turn);
    const calls = new Map<number, { id: string; name: string; arguments: string }>();
    const choices = new Set<number>();
    let iterating = false;
    try {
      const response = await client.chat.completions.create({ ...base, ...extra, stream: true }, { signal });
      iterating = true;
      for await (const chunk of response) {
        turn.chunks.push({ id: chunk.id, model: chunk.model, created: chunk.created, warnings: warnings(chunk) });
        if (!chunk.choices.length) {
          turn.lastEmptyChoiceUsage = chunk.usage?.total_tokens ?? 0;
          if (chunk.usage) turn.usage.push(chunk.usage.total_tokens);
        }
        for (const choice of chunk.choices) {
          choices.add(choice.index);
          turn.text += choice.delta.content ?? "";
          if (choice.finish_reason) turn.finishes.push(choice.finish_reason);
          for (const call of choice.delta.tool_calls ?? []) {
            const value = calls.get(call.index) ?? { id: "", name: "", arguments: "" };
            if (call.id) value.id = call.id;
            if (call.function?.name) value.name = call.function.name;
            if (call.function?.arguments) {
              value.arguments += call.function.arguments;
              turn.fragments.push(call.function.arguments);
            }
            calls.set(call.index, value);
          }
        }
      }
      turn.tools = [...calls.values()];
      turn.choices = choices.size;
    } catch (error) {
      turn.error = String(error);
      turn.iterationError = iterating;
      if (error instanceof OpenAI.APIError) turn.status = error.status;
    }
  }

  try {
    switch (input.scenario) {
      case "chat-unary-identity":
        await unary();
        break;
      case "chat-cancellation": {
        if (!input.disconnectURL) throw new Error("missing native disconnect observation endpoint");
        const controller = new AbortController();
        const cursor = await client.chat.completions.create({ ...base, stream: true }, {
          signal: AbortSignal.any([signal, controller.signal]),
        });
        result.firstText = "";
        for await (const chunk of cursor) {
          result.firstText += chunk.choices[0]?.delta.content ?? "";
          if (result.firstText) {
            const pending = await fetch(input.disconnectURL, { method: "HEAD", signal });
            result.heldBeforeAbort = pending.status === 204;
            result.aborted = !signal.aborted;
            controller.abort();
            break;
          }
        }
        if (result.aborted) {
          const observed = await fetch(input.disconnectURL, { signal: AbortSignal.timeout(2_000) });
          result.disconnected = observed.status === 204;
          await observed.body?.cancel();
        }
        await unary();
        break;
      }
      case "chat-pre-output-fallback":
        await unary();
        await unary({ tools });
        break;
      case "chat-post-output-no-replay":
        await stream();
        break;
      case "chat-warnings":
        await unary({ seed: 7 });
        await stream({ seed: 7 });
        break;
      case "chat-tool-stream":
        await stream({ stream_options: { include_usage: true } });
        await stream({ tools, stream_options: { include_usage: true } });
        break;
      case "chat-partial-and-empty":
        await unary({ tools });
        await stream({ tools });
        await unary();
        break;
      case "chat-empty-tool-args":
        await stream({ tools: [{ type: "function", function: { name: "weather", parameters: { type: "object", properties: {} } } }] });
        break;
      case "chat-multiple-choices-refused":
        await unary({ n: 2 });
        break;
      case "chat-structured": {
        await unary({ response_format: { type: "json_schema", json_schema: { name: "answer", strict: true, schema } } });
        const parsed = await client.chat.completions.parse({
          ...base, response_format: zodResponseFormat(z.object({ answer: z.union([z.string(), z.null()]) }), "answer"),
        }, { signal });
        result.turns.push({ parsed: parsed.choices[0]?.message.parsed, warnings: warnings(parsed) });
        break;
      }
      case "chat-parallel-fallback":
        await unary({ tools, parallel_tool_calls: false });
        await stream({ tools, parallel_tool_calls: false });
        break;
      case tokenLimitScenario:
        for (const [field, limit] of tokenLimits) {
          await unary({ [field]: limit });
          await stream({ [field]: limit });
        }
        break;
      default:
        throw new Error(`unknown OpenAI Node scenario ${input.scenario}`);
    }
    result.completed = true;
  } catch (error) {
    result.error = String(error);
  }
  return result;
}
