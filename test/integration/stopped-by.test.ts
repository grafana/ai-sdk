import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

describe("tool-loop stop causes preserve the UI protocol", () => {
  it.each([false, true])("retains the completed answer when step callback abort=%s", async abort => {
    const response = await fetchScenario(abort ? "stopped-by-step-abort" : "stopped-by-model");
    expect(response.status).toBe(200);
    const chunks: UIMessageChunk[] = [];
    for await (const parsed of parseJsonEventStream({ stream: response.body!, schema: uiMessageChunkSchema })) {
      if (!parsed.success) throw parsed.error;
      chunks.push(parsed.value);
    }
    expect(chunks.map(chunk => chunk.type)).toEqual([
      "start", "start-step", "text-start", "text-delta", "text-delta", "text-end", "finish-step", abort ? "abort" : "finish",
    ]);
    expect(chunks.at(-1)).toEqual(abort
      ? { type: "abort", reason: "stopped after completed step" }
      : { type: "finish", finishReason: "stop" });
    for (const chunk of chunks) expect(chunk).not.toHaveProperty("stoppedBy");

    let message: UIMessage | undefined;
    const errors: unknown[] = [];
    for await (const next of readUIMessageStream({
      stream: new ReadableStream<UIMessageChunk>({ start(controller) {
        for (const chunk of chunks) controller.enqueue(chunk);
        controller.close();
      } }),
      onError: error => errors.push(error),
    })) message = next;
    expect(errors).toEqual([]);
    expect(message?.parts.find(part => part.type === "text")).toMatchObject({ text: "Hello, world!", state: "done" });
  });
});
