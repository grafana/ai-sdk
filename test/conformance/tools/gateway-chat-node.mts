import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { ChatCapture, DriverInput } from "./gateway-inbound-scenarios.mts";

const { baseURL, token, request } = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const client = new OpenAI({ baseURL, apiKey: token, maxRetries: 0, timeout: 15_000 });
const result: ChatCapture = { id: "", model: "", created: 0, choices: [], finishes: [], usage: [], completed: false };
const choices = new Map<number, { text: string; tools: Map<number, ChatCapture["choices"][number]["tools"][number]> }>();
try {
  const stream = await client.chat.completions.create(
    { ...request, stream: true } as OpenAI.Chat.Completions.ChatCompletionCreateParamsStreaming,
    { signal: AbortSignal.timeout(15_000) },
  );
  for await (const chunk of stream) {
    if (!result.id) Object.assign(result, { id: chunk.id, model: chunk.model, created: chunk.created });
    if (chunk.id !== result.id || chunk.model !== result.model || chunk.created !== result.created) throw new Error("Chat response identity changed within a stream");
    if (chunk.usage) {
      if (chunk.choices.length || !result.finishes.length) throw new Error("Chat usage must follow the terminal choice");
      const { prompt_tokens: prompt, completion_tokens: completion, total_tokens: total } = chunk.usage;
      result.usage.push({ prompt, completion, total });
    }
    for (const { index, delta, finish_reason: reason } of chunk.choices) {
      let choice = choices.get(index);
      if (!choice) choices.set(index, choice = { text: "", tools: new Map() });
      choice.text += delta.content ?? "";
      for (const part of delta.tool_calls ?? []) {
        let call = choice.tools.get(part.index);
        if (!call) choice.tools.set(part.index, call = { id: "", name: "", arguments: "" });
        call.id += part.id ?? "";
        call.name += part.function?.name ?? "";
        call.arguments += part.function?.arguments ?? "";
      }
      if (reason) result.finishes.push({ index, reason });
    }
  }
  result.completed = true;
} catch (error) {
  result.error = String(error);
}
result.choices = [...choices].sort(([a], [b]) => a - b).map(([index, { text, tools }]) => ({
  index, text, tools: [...tools].sort(([a], [b]) => a - b).map(([, tool]) => tool),
}));
console.log(JSON.stringify(result));
