import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

it("assembles output after a native Responses event larger than the startup budget", async () => {
  const response = await fetchScenario("native-sse-large-startup-event");
  expect(response.status).toBe(200);
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({ stream: response.body!, schema: uiMessageChunkSchema })) {
    if (!parsed.success) throw parsed.error;
    chunks.push(parsed.value);
  }
  expect(chunks.filter(chunk => chunk.type === "error")).toEqual([]);
  expect(chunks.find(chunk => chunk.type === "text-delta")).toMatchObject({ delta: "accepted" });
  expect(chunks.at(-1)).toMatchObject({ type: "finish", finishReason: "stop" });

  let message: UIMessage | undefined;
  for await (const next of readUIMessageStream({
    stream: new ReadableStream<UIMessageChunk>({
      start(controller) {
        chunks.forEach(chunk => controller.enqueue(chunk));
        controller.close();
      },
    }),
    onError: error => { throw error; },
  })) message = next;
  expect(message?.parts).toEqual([
    { type: "step-start" },
    { type: "text", text: "accepted", state: "done", providerMetadata: { openai: { itemId: "msg_1" } } },
  ]);
});
