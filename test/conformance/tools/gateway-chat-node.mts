import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { ChatCapture, DriverInput } from "./gateway-inbound-scenarios.mts";

const { baseURL, token, model, prompt } = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const client = new OpenAI({ baseURL, apiKey: token, maxRetries: 0, timeout: 15_000 });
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
console.log(JSON.stringify(result));
