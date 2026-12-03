import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import {
  extractJsonMiddleware,
  readUIMessageStream,
  simulateReadableStream,
  uiMessageChunkSchema,
  wrapLanguageModel,
  type UIMessage,
  type UIMessageChunk,
} from "ai";
import { MockLanguageModelV4 } from "ai/test";
import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import expected from "../conformance/ui/extract-json/expected.json";
import fixtures from "../conformance/ui/extract-json/input.json";

type TextChunk = Extract<UIMessageChunk, { type: "text-start" | "text-delta" | "text-end" }>;

function textLifecycles(chunks: TextChunk[]) {
  const ids: string[] = [];
  const lifecycle: string[] = [];
  const text = new Map<string, string>();
  for (const chunk of chunks) {
    if (chunk.type === "text-start") {
      expect(text.has(chunk.id)).toBe(false);
      text.set(chunk.id, "");
      ids.push(chunk.id);
      lifecycle.push(`start:${chunk.id}`);
    } else if (chunk.type === "text-delta") {
      const prior = text.get(chunk.id);
      expect(prior).toBeDefined();
      expect(lifecycle).not.toContain(`end:${chunk.id}`);
      text.set(chunk.id, prior + chunk.delta);
    } else {
      expect(text.has(chunk.id)).toBe(true);
      expect(lifecycle).not.toContain(`end:${chunk.id}`);
      lifecycle.push(`end:${chunk.id}`);
    }
  }
  return { lifecycle, text: ids.map(id => text.get(id)) };
}

describe("extract JSON middleware", () => {
  it.each(["default", "custom"] as const)("matches pinned %s transforms and assembles Go SSE without text loss", async name => {
    const options = name === "custom"
      ? { transform: (text: string) => text.replace(/^PREFIX/, "").replace(/SUFFIX$/, "") }
      : undefined;
    const reference = wrapLanguageModel({
      model: new MockLanguageModelV4({
        doStream: {
          stream: simulateReadableStream({
            chunks: fixtures[name] as TextChunk[],
            initialDelayInMs: null,
            chunkDelayInMs: null,
          }),
        },
      }),
      middleware: extractJsonMiddleware(options),
    });
    const referenceParts = await reference.doStream({ prompt: [] });
    const referenceText: TextChunk[] = [];
    for await (const part of referenceParts.stream) {
      if (part.type === "text-start" || part.type === "text-delta" || part.type === "text-end") {
        referenceText.push(part);
      }
    }
    expect(textLifecycles(referenceText)).toEqual(expected[name]);

    const response = await fetchScenario(`extract-json-${name}`);
    expect(response.status).toBe(200);
    const chunks: UIMessageChunk[] = [];
    for await (const result of parseJsonEventStream({
      stream: response.body!,
      schema: uiMessageChunkSchema,
    })) {
      if (!result.success) throw result.error;
      chunks.push(result.value);
    }
    expect(textLifecycles(chunks.filter(chunk =>
      chunk.type === "text-start" || chunk.type === "text-delta" || chunk.type === "text-end",
    ))).toEqual(expected[name]);

    let message: UIMessage | undefined;
    for await (const next of readUIMessageStream({
      stream: simulateReadableStream({ chunks, initialDelayInMs: null, chunkDelayInMs: null }),
      terminateOnError: true,
    })) message = next;
    expect(message?.parts.filter(part => part.type === "text").map(part => part.text)).toEqual(expected[name].text);
  });
});
