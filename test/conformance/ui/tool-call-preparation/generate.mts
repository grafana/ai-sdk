import { readFileSync, writeFileSync } from "node:fs";
import { streamText, tool } from "../../tools/node_modules/ai/src/index.ts";
import { z } from "../../tools/node_modules/zod/index.js";

const parts = readFileSync(new URL("input.jsonl", import.meta.url), "utf8")
  .trim().split("\n").map((line) => JSON.parse(line));
const result = streamText({
  model: {
    specificationVersion: "v4",
    provider: "test",
    modelId: "test-model",
    supportedUrls: {},
    doStream: async () => ({
      stream: new ReadableStream({
        start(controller) {
          parts.forEach((part) => controller.enqueue(part));
          controller.close();
        },
      }),
    }),
  } as never,
  prompt: "test",
  tools: {
    lookup: tool({
      inputSchema: z.object({ value: z.string() }),
      execute: async (input) => input.value,
    }),
  },
  repairToolCall: async ({ toolCall }) => ({
    ...toolCall,
    input: '{"value":" fixed "}',
  }),
  experimental_refineToolInput: {
    lookup: ({ value }) => ({ value: value.trim() }),
  },
});
const output: string[] = [];
for await (const chunk of result.toUIMessageStream({ generateMessageId: () => "message-1" })) {
  output.push(JSON.stringify(chunk));
}
writeFileSync(new URL("expected.jsonl", import.meta.url), `${output.join("\n")}\n`);
