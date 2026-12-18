import { describe, it, expect } from "vitest";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { convertToModelMessages, readUIMessageStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { fetchScenario } from "./helpers.js";

describe("SSE wire format", () => {
  it("simple-text scenario produces parseable SSE chunks", async () => {
    const res = await fetchScenario("simple-text");

    expect(res.status).toBe(200);
    expect(res.headers.get("content-type")).toBe("text/event-stream");
    expect(res.headers.get("x-vercel-ai-ui-message-stream")).toBe("v1");

    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    const reader = stream.getReader();
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      expect(value.success).toBe(true);
      if (value.success) {
        chunks.push(value.value);
      }
    }

    expect(chunks.length).toBeGreaterThanOrEqual(5);

    const types = chunks.map((c) => c.type);
    expect(types).toContain("start");
    expect(types).toContain("text-delta");
    expect(types).toContain("finish");
    expect(types).toContain("text-start");
    expect(types).toContain("text-end");
    expect(types).toContain("start-step");
    expect(types).toContain("finish-step");

    const textDeltas = chunks.filter(
      (c): c is UIMessageChunk & { type: "text-delta" } =>
        c.type === "text-delta",
    );
    const fullText = textDeltas.map((c) => c.delta).join("");
    expect(fullText).toBe("Hello, world!");
  });

  it("assembles CR-delimited provider data without dispatching an incomplete final frame", async () => {
    const res = await fetchScenario("provider-sse-framing");
    expect(res.status).toBe(200);
    const stream = parseJsonEventStream({ stream: res.body!, schema: uiMessageChunkSchema });
    const chunks: UIMessageChunk[] = [];
    for await (const part of stream) {
      expect(part.success).toBe(true);
      if (part.success) chunks.push(part.value);
    }
    expect(chunks.filter(chunk => chunk.type === "text-delta").map(chunk => chunk.delta)).toEqual(["日本 🌷"]);
    expect(chunks).toContainEqual({ type: "finish", finishReason: "stop" });
    expect(chunks.some(chunk => chunk.type === "error")).toBe(false);

    let last: UIMessage | undefined;
    for await (const message of readUIMessageStream({
      stream: ReadableStream.from(chunks),
      terminateOnError: true,
    })) {
      last = message;
    }
    expect(last?.parts).toContainEqual({ type: "text", text: "日本 🌷", state: "done" });
  });

  it("preserves prior text and reports a terminal error for an oversized provider event", async () => {
    const res = await fetchScenario("compatible-sse-event-limit");
    expect(res.status).toBe(200);

    const chunks: UIMessageChunk[] = [];
    for await (const part of parseJsonEventStream({ stream: res.body!, schema: uiMessageChunkSchema })) {
      expect(part.success).toBe(true);
      if (part.success) chunks.push(part.value);
    }

    expect(chunks.filter(chunk => chunk.type === "text-delta").map(chunk => chunk.delta)).toEqual(["before the limit"]);
    expect(chunks.filter(chunk => chunk.type === "error")).toEqual([
      { type: "error", errorText: "Provider event exceeded the size limit" },
    ]);
    expect(chunks.at(-1)).toEqual({ type: "finish", finishReason: "error" });

    const errors: unknown[] = [];
    let last: UIMessage | undefined;
    for await (const message of readUIMessageStream({
      stream: ReadableStream.from(chunks),
      onError: error => errors.push(error),
    })) {
      last = message;
    }
    expect(errors).toHaveLength(1);
    expect(last?.parts).toContainEqual({ type: "text", text: "before the limit", state: "done" });
  });

  it("applies step metadata before forwarding finish-step", async () => {
    const res = await fetchScenario("finish-step-metadata");
    expect(res.status).toBe(200);

    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });
    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    expect(chunks.slice(-4)).toEqual([
      expect.objectContaining({ type: "text-end" }),
      { type: "message-metadata", messageMetadata: { step: 1 } },
      { type: "finish-step" },
      { type: "finish", finishReason: "stop" },
    ]);

    let snapshot: UIMessage | undefined;
    for await (const message of readUIMessageStream({
      stream: new ReadableStream<UIMessageChunk>({
        start(controller) {
          for (const chunk of chunks.slice(0, -1)) controller.enqueue(chunk);
          controller.close();
        },
      }),
      terminateOnError: true,
    })) {
      snapshot = message;
    }
    expect(snapshot?.metadata).toEqual({ step: 1 });
    expect(snapshot?.parts).toContainEqual(
      expect.objectContaining({ type: "text", text: "Hello, world!", state: "done" }),
    );
  });

  it("preserves a length finish reason", async () => {
    const res = await fetchScenario("finish-reason-length");
    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    expect(chunks).toContainEqual({
      type: "finish",
      finishReason: "length",
    });
  });

  it("preserves an interrupted finish reason without an error", async () => {
    const res = await fetchScenario("finish-reason-interrupted");
    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    expect(chunks.filter((c) => c.type === "error")).toEqual([]);
    expect(chunks.filter((c) => c.type === "start-step")).toHaveLength(1);
    expect(chunks).toContainEqual({
      type: "tool-input-available",
      toolCallId: "call-1",
      toolName: "lookup",
      input: { city: "Paris" },
    });
    expect(chunks.at(-1)).toEqual({
      type: "finish",
      finishReason: "interrupted",
    });
  });

  it("preserves metadata-only structured text deltas", async () => {
    const res = await fetchScenario("text-metadata-only-delta");
    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    expect(chunks).toContainEqual({
      type: "text-delta",
      id: "text-1",
      delta: "",
      providerMetadata: { test: { signature: "test-signature" } },
    });
  });

  it("invalid provider tool input preserves separate input and provider errors", async () => {
    const res = await fetchScenario("invalid-provider-tool");
    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    expect(chunks).toContainEqual({
      type: "tool-input-error",
      toolCallId: "search-1",
      toolName: "web_search",
      input: {},
      providerExecuted: true,
      errorText: "An error occurred.",
    });
    expect(chunks).toContainEqual({
      type: "tool-output-error",
      toolCallId: "search-1",
      providerExecuted: true,
      errorText:
        '{"type":"web_search_tool_result_error","errorCode":"invalid_tool_input"}',
    });
  });

  it("provider tool output marks only the preview as preliminary and omits absent dynamic", async () => {
    const res = await fetchScenario("provider-tool-metadata");
    const stream = parseJsonEventStream({
      stream: res.body!,
      schema: uiMessageChunkSchema,
    });

    const chunks: UIMessageChunk[] = [];
    for await (const value of stream) {
      expect(value.success).toBe(true);
      if (value.success) chunks.push(value.value);
    }

    const toolCall = chunks.find(
      (chunk) => chunk.type === "tool-input-available",
    );
    expect(toolCall).toMatchObject({ dynamic: false });

    const toolOutputs = chunks.filter(
      (chunk) => chunk.type === "tool-output-available",
    );
    expect(toolOutputs).toHaveLength(2);
    for (const chunk of toolOutputs) {
      expect(chunk).not.toHaveProperty("dynamic");
    }
    expect(toolOutputs[0]).toMatchObject({ output: { stage: "preview" }, providerExecuted: true, preliminary: true });
    expect(toolOutputs[1]).toMatchObject({ output: { stage: "final" }, providerExecuted: true });
    expect(toolOutputs[1]).not.toHaveProperty("preliminary");

    let message: UIMessage | undefined;
    for await (const next of readUIMessageStream({
      stream: new ReadableStream<UIMessageChunk>({ start(controller) { chunks.forEach(chunk => controller.enqueue(chunk)); controller.close(); } }),
      terminateOnError: true,
    })) message = next;
    if (!message) {
      throw new Error("Expected an assembled UI message");
    }
    const toolPart = message.parts.find(part => "toolCallId" in part && part.toolCallId === "image-1");
    expect(toolPart).toMatchObject({ state: "output-available", output: { stage: "final" } });
    expect(toolPart).not.toHaveProperty("preliminary", true);
    const history = await convertToModelMessages([message]);
    const results = history.flatMap(({ content }) =>
      Array.isArray(content) ? content.filter(part => part.type === "tool-result") : [],
    );
    expect(results).toMatchObject([{ toolCallId: "image-1", output: { type: "json", value: { stage: "final" } } }]);

    expect(chunks).toContainEqual({
      type: "custom",
      kind: "openai.compaction",
      providerMetadata: {
        openai: { itemId: "cmp-1", encryptedContent: "encrypted" },
      },
    });
  });

  it("unknown scenario returns 404", async () => {
    const res = await fetchScenario("nonexistent");
    expect(res.status).toBe(404);
  });
});
