import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

it("preserves partial Responses output without executing a completed local call", async () => {
  const res = await fetchScenario("provider-interruption");
  expect(res.status).toBe(200);
  const chunks: UIMessageChunk[] = [];
  for await (const part of parseJsonEventStream({ stream: res.body!, schema: uiMessageChunkSchema })) {
    expect(part.success).toBe(true);
    if (part.success) chunks.push(part.value);
  }

  expect(chunks.filter(chunk => chunk.type === "start-step")).toHaveLength(1);
  expect(chunks.filter(chunk => chunk.type === "finish")).toEqual([
    { type: "finish", finishReason: "interrupted" },
  ]);
  expect(chunks.at(-1)).toEqual({ type: "finish", finishReason: "interrupted" });
  expect(chunks.some(chunk => chunk.type === "text-end" || chunk.type === "error" || chunk.type.startsWith("tool-output-"))).toBe(false);
  expect(chunks).toContainEqual(expect.objectContaining({
    type: "tool-input-available", toolCallId: "call_1", toolName: "lookup", input: { city: "Paris" },
  }));

  let message: UIMessage | undefined;
  for await (const snapshot of readUIMessageStream({ stream: ReadableStream.from(chunks), terminateOnError: true })) {
    message = snapshot;
  }
  expect(message?.parts).toEqual([
    { type: "step-start" },
    expect.objectContaining({ type: "tool-lookup", toolCallId: "call_1", state: "input-available", input: { city: "Paris" } }),
    { type: "text", text: "Partial answer", state: "streaming", providerMetadata: { openai: { itemId: "msg_1" } } },
  ]);
});
