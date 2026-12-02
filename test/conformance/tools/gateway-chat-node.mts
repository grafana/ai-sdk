import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { ChatCapture, DriverInput } from "./gateway-inbound-scenarios.mts";
import { continuationScenario, type ContinuationCapture } from "./gateway-chat-protocol.mts";

const input = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const { baseURL, token } = input;
const client = new OpenAI({ baseURL, apiKey: token, maxRetries: 0, timeout: 15_000 });
const capture = input.scenario === continuationScenario ? await continueTool() : await streamText();
console.log(JSON.stringify(capture));

async function continueTool(): Promise<ContinuationCapture> {
  const { model, prompt } = input;
  const messages: OpenAI.Chat.Completions.ChatCompletionMessageParam[] = [{ role: "user", content: prompt }];
  const tools: OpenAI.Chat.Completions.ChatCompletionTool[] = [{ type: "function", function: {
    name: "weather", parameters: { type: "object", properties: { city: { type: "string" } }, required: ["city"] },
  } }];
  const signal = AbortSignal.timeout(15_000);
  try {
    const first = await client.chat.completions.create({ model, messages, tools }, { signal });
    const choice = first.choices[0];
    const calls = choice?.message.tool_calls;
    const tool = calls?.[0];
    if (calls?.length !== 1 || !tool || tool.type !== "function") throw new Error("expected one SDK function call");
    const next = await client.chat.completions.create({ model, tools, messages: [
      ...messages, choice.message, { role: "tool", tool_call_id: tool.id, content: "sunny" },
    ] }, { signal });
    return { completed: true, continuation: { finish: choice.finish_reason, id: tool.id, name: tool.function.name,
      arguments: tool.function.arguments, text: next.choices[0]?.message.content ?? undefined } };
  } catch (error) {
    return { completed: false, error: String(error) };
  }
}

async function streamText(): Promise<ChatCapture> {
  const { model, prompt, scenario } = input;
  if (scenario !== "chat-text-stream") throw new Error(`unknown OpenAI Node scenario ${scenario}`);
  const result: ChatCapture = { text: "", finishes: [], usage: [], choices: 0, completed: false };
  const choices = new Set<number>();
  try {
    const stream = await client.chat.completions.create({
      model, messages: [{ role: "user", content: prompt }], stream: true, stream_options: { include_usage: true },
    }, { signal: AbortSignal.timeout(15_000) });
    for await (const chunk of stream) {
      if (chunk.choices.length === 0 && chunk.usage) result.usage.push(chunk.usage.total_tokens);
      for (const choice of chunk.choices) {
        choices.add(choice.index);
        if (choice.index === 0) result.text += choice.delta.content ?? "";
        if (choice.finish_reason) result.finishes.push(choice.finish_reason);
      }
    }
    result.completed = true;
  } catch (error) {
    result.error = String(error);
  }
  result.choices = choices.size;
  return result;
}
