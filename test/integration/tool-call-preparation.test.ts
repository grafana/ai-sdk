import { describe, expect, it } from "vitest";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import {
  readUIMessageStream,
  uiMessageChunkSchema,
  type UIMessage,
  type UIMessageChunk,
} from "ai";
import { fetchScenario } from "./helpers.js";

async function readScenario(name: string) {
  const response = await fetchScenario(name);
  expect(response.status).toBe(200);
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({
    stream: response.body!,
    schema: uiMessageChunkSchema,
  })) {
    expect(parsed.success).toBe(true);
    if (parsed.success) chunks.push(parsed.value);
  }
  let message: UIMessage | undefined;
  for await (const next of readUIMessageStream({
    stream: new ReadableStream<UIMessageChunk>({
      start(controller) {
        chunks.forEach((chunk) => controller.enqueue(chunk));
        controller.close();
      },
    }),
    terminateOnError: true,
  })) {
    message = next;
  }
  return { chunks, parts: message?.parts.slice(1) };
}

describe("tool call preparation", () => {
  it("keeps raw deltas and assembles the renamed call with the refined input", async () => {
    const { chunks, parts } = await readScenario("tool-call-preparation");
    const input = { value: "fixed" };
    expect(chunks).toContainEqual({
      type: "tool-input-delta", toolCallId: "call-1", inputTextDelta: '{"value":42}',
    });
    expect(chunks).toContainEqual({
      type: "tool-input-available", toolCallId: "call-1", toolName: "lookup", input, title: "",
    });
    expect(chunks).toContainEqual({
      type: "tool-output-available", toolCallId: "call-1", output: input,
    });
    expect(parts).toEqual([expect.objectContaining({
      type: "tool-lookup", toolCallId: "call-1", state: "output-available",
      input, output: input, title: "",
    })]);
  });

  it.each([
    { scenario: "static-to-dynamic", dynamic: false, type: "tool-lookup" },
    { scenario: "dynamic-to-static", dynamic: true, type: "dynamic-tool", toolName: "lookup" },
  ])("preserves one UI part for a $scenario rename", async ({ scenario, dynamic, type, toolName }) => {
    const { chunks, parts } = await readScenario(`tool-call-preparation-${scenario}`);
    const input = { value: "fixed" };
    expect(chunks).toContainEqual({
      type: "tool-input-available", toolCallId: "call-1", toolName: "lookup", input, dynamic, title: "",
    });
    expect(parts).toEqual([expect.objectContaining({
      type, toolCallId: "call-1", state: "output-available", input, output: input, title: "",
      ...(toolName ? { toolName } : {}),
    })]);
  });

  it("retains the original call and input on refinement failure", async () => {
    const { chunks, parts } = await readScenario("tool-call-preparation-failed");
    const input = { value: 42 };
    expect(chunks).toContainEqual({
      type: "tool-input-error", toolCallId: "call-1", toolName: "unavailable",
      dynamic: true, input, title: "Old tool title",
      errorText: 'refining input for tool "lookup": refinement failed',
    });
    expect(chunks.some((chunk) => chunk.type === "tool-output-available")).toBe(false);
    expect(parts).toEqual([expect.objectContaining({
      type: "tool-unavailable", toolCallId: "call-1", state: "output-error", input, title: "Old tool title",
    })]);
  });
});
