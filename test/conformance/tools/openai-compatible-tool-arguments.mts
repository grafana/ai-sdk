import { readFileSync, writeFileSync } from "node:fs";
import assert from "node:assert/strict";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import { jsonSchema, stepCountIs, streamText, tool } from "ai";
import { withReplayServer } from "./replay-server.mts";

const dataDir = new URL("../testdata/openai-compatible-tool-arguments/", import.meta.url);
type ArgumentsCase = { name: string; response: object; chunks: object[] };

async function snapshot(tc: ArgumentsCase) {
  const prompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "test" }] }];
  const model = (port: number) => createOpenAICompatible({
    name: "openai-compatible",
    baseURL: `http://127.0.0.1:${port}/v1`,
    apiKey: "test-api-key",
  })("test-model");

  const unary = await withReplayServer(JSON.stringify(tc.response), { "Content-Type": "application/json" }, async port => {
    const result = await model(port).doGenerate({ prompt });
    return result.content;
  });

  const chunks = tc.chunks.map(chunk => `data: ${JSON.stringify(chunk)}\n\n`).join("") + "data: [DONE]\n\n";

  return withReplayServer(chunks, { "Content-Type": "text/event-stream" }, async port => {
    const stream = [];
    const result = await model(port).doStream({ prompt });
    for await (const part of result.stream) {
      if (part.type === "error") throw part.error;
      if (part.type === "tool-call" || part.type.startsWith("tool-input-")) stream.push(part);
    }

    const executed: unknown[] = [];
    const core = streamText({
      model: model(port),
      prompt: "test",
      maxRetries: 0,
      stopWhen: stepCountIs(1),
      tools: { lookup: tool({
        inputSchema: jsonSchema({ type: "object" }),
        execute: async input => { executed.push(input); return "ok"; },
      }) },
    });
    const calls = await core.toolCalls;
    assert.equal(calls.length, 1);
    return { name: tc.name, unary, stream, core: {
      input: calls[0].input, invalid: calls[0].invalid === true, executed,
    } };
  });
}

export async function generateOpenAICompatibleToolArguments(): Promise<void> {
  const cases: ArgumentsCase[] = JSON.parse(readFileSync(new URL("cases.json", dataDir), "utf8"));
  const lines = [];
  for (const tc of cases) lines.push(JSON.stringify(await snapshot(tc)));
  writeFileSync(new URL("expected.jsonl", dataDir), lines.join("\n") + "\n");
}
