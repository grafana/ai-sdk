import { describe, expect, it } from "vitest";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { fetchScenario } from "./helpers.js";

describe("Grafana event backstop", () => {
  it("preserves prior text and reports one terminal error for a filtered oversized raw event", async () => {
    const response = await fetchScenario("grafana-event-bound");
    expect(response.status).toBe(200);
    const chunks: UIMessageChunk[] = [];
    for await (const parsed of parseJsonEventStream({
      stream: response.body!,
      schema: uiMessageChunkSchema,
    })) {
      expect(parsed.success).toBe(true);
      if (parsed.success) chunks.push(parsed.value);
    }
    expect(chunks.filter(chunk => chunk.type === "error")).toEqual([
      { type: "error", errorText: "Gateway event exceeded the fixed limit" },
    ]);
    expect(chunks.filter(chunk => chunk.type === "text-delta")).toEqual([
      { type: "text-delta", id: "a", delta: "before the limit" },
    ]);
    expect(chunks.at(-1)).toEqual({ type: "finish", finishReason: "error" });
    const errors: unknown[] = [];
    let snapshot: UIMessage | undefined;
    for await (const message of readUIMessageStream({
      stream: new ReadableStream<UIMessageChunk>({
        start(controller) {
          for (const chunk of chunks) controller.enqueue(chunk);
          controller.close();
        },
      }),
      onError: error => errors.push(error),
    })) {
      snapshot = message;
    }
    expect(errors).toHaveLength(1);
    expect(snapshot?.parts).toContainEqual(
      expect.objectContaining({ type: "text", text: "before the limit", state: "done" }),
    );
  });
});
