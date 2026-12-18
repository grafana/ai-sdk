import { expect, it } from "vitest";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { fetchScenario } from "./helpers.js";

it("preserves application attribution across tool input, output and assembled messages", async () => {
  const response = await fetchScenario("application-tool-metadata");
  expect(response.status).toBe(200);
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({ stream: response.body!, schema: uiMessageChunkSchema })) {
    expect(parsed.success).toBe(true);
    if (parsed.success) chunks.push(parsed.value);
  }
  const metadata = { clientName: "test-mcp", nested: { version: 1 } };
  for (const type of ["tool-input-start", "tool-input-available", "tool-input-error", "tool-output-available", "tool-output-error"]) {
    const selected = chunks.filter(chunk => chunk.type === type && "toolCallId" in chunk && chunk.toolCallId !== "plain");
    expect(selected.length).toBeGreaterThan(0);
    for (const chunk of selected) expect(chunk).toMatchObject({ toolMetadata: metadata });
  }
  for (const chunk of chunks.filter(chunk => "toolCallId" in chunk && chunk.toolCallId === "plain")) {
    expect(chunk).not.toHaveProperty("toolMetadata");
  }
  let message: UIMessage | undefined;
  for await (const next of readUIMessageStream({
    stream: new ReadableStream<UIMessageChunk>({ start(controller) { chunks.forEach(chunk => controller.enqueue(chunk)); controller.close(); } }),
    terminateOnError: true,
  })) message = next;
  expect(message?.parts.find(part => part.type === "dynamic-tool")).toMatchObject({ toolCallId: "success", state: "output-available", output: "ok", toolMetadata: metadata });
  for (const name of ["failure", "invalid"]) {
    expect(message?.parts.find(part => part.type === `tool-${name}`)).toMatchObject({ state: "output-error", toolMetadata: metadata });
  }
});
