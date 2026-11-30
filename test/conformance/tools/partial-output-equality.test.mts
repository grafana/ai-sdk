import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { type LanguageModelV4, type LanguageModelV4StreamPart } from "@ai-sdk/provider";
import { Output, streamText } from "ai";

const vectors = JSON.parse(
  readFileSync(new URL("../ui/partial-output-equality/vectors.json", import.meta.url), "utf8"),
) as { name: string; deltas: string[]; js: string[] }[];

for (const { name, deltas, js } of vectors) {
  test(`pinned streamText partials: ${name}`, async () => {
    const id = "text-1";
    const parts: LanguageModelV4StreamPart[] = [
      { type: "text-start", id },
      ...deltas.map(delta => ({ type: "text-delta" as const, id, delta })),
      { type: "text-end", id },
      {
        type: "finish",
        finishReason: { unified: "stop", raw: undefined },
        usage: {
          inputTokens: { total: undefined, noCache: undefined, cacheRead: undefined, cacheWrite: undefined },
          outputTokens: { total: undefined, text: undefined, reasoning: undefined },
        },
      },
    ];
    const model: LanguageModelV4 = {
      specificationVersion: "v4",
      provider: "test",
      modelId: "test",
      supportedUrls: {},
      async doGenerate() { throw new Error("streaming only"); },
      async doStream() {
        return {
          stream: new ReadableStream<LanguageModelV4StreamPart>({
            start(controller) {
              for (const part of parts) controller.enqueue(part);
              controller.close();
            },
          }),
        };
      },
    };
    const result = streamText({ model, prompt: "test", maxRetries: 0, output: Output.json() });
    const partials = [];
    for await (const partial of result.partialOutputStream) {
      partials.push(JSON.stringify(partial));
    }
    assert.deepEqual(partials, js);
    assert.equal(await result.text, deltas.join(""));
  });
}
