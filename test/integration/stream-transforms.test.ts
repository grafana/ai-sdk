import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { readUIMessageStream, smoothStream, streamText, tool, jsonSchema, uiMessageChunkSchema, type TextStreamPart, type UIMessage, type UIMessageChunk } from "ai";
import { MockLanguageModelV4 } from "ai/test";
import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

async function assemble(body: ReadableStream<Uint8Array>, onError?: (error: unknown) => void) {
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({ stream: body, schema: uiMessageChunkSchema })) {
    if (!parsed.success) throw parsed.error;
    chunks.push(parsed.value);
  }
  let message: UIMessage | undefined;
  for await (const next of readUIMessageStream({
    stream: new ReadableStream<UIMessageChunk>({
      start(controller) {
        chunks.forEach(chunk => controller.enqueue(chunk));
        controller.close();
      },
    }),
    terminateOnError: onError === undefined,
    onError,
  })) message = next;
  return { chunks, parts: message?.parts };
}

function assertTransformedMessage({ chunks, parts }: Awaited<ReturnType<typeof assemble>>) {
  expect(chunks.slice(-2).map(c => c.type)).toEqual(["finish-step", "finish"]);
  expect(chunks.filter(c => c.type === "text-delta")).toEqual([{ type: "text-delta", id: "text-1", delta: "CHECKING " }]);
  expect(chunks.filter(c => c.type === "tool-output-available")).toEqual([
    expect.objectContaining({ type: "tool-output-available", toolCallId: "local-1", output: { status: "redacted" } }),
  ]);
  expect(parts).toEqual([
    { type: "step-start" },
    expect.objectContaining({ type: "text", state: "done", text: "CHECKING " }),
    expect.objectContaining({ type: "tool-lookup", toolCallId: "local-1", state: "output-available", output: { status: "redacted" } }),
  ]);
}

describe("post-orchestration stream transforms", () => {
  it("assembles transformed text and local tool output from Go", async () => {
    const response = await fetchScenario("stream-transforms");
    expect(response.status).toBe(200);
    assertTransformedMessage(await assemble(response.body!));
  });

  it("assembles a queued provider finish when smoothing exceeds the chunk budget", async () => {
    const response = await fetchScenario("stream-transform-paced-finish");
    expect(response.status).toBe(200);
    const { chunks, parts } = await assemble(response.body!);
    expect(chunks.map(c => c.type)).toEqual(["start", "start-step", "text-start", "text-delta", "text-delta", "text-end", "finish-step", "finish"]);
    expect(chunks.at(-1)).toEqual({ type: "finish", finishReason: "stop" });
    expect(parts).toEqual([{ type: "step-start" }, { type: "text", state: "done", text: "Hello, world!" }]);
  });

  it("assembles a stopped prefix when the transform supplies terminal parts", async () => {
    const response = await fetchScenario("stream-transform-stop");
    expect(response.status).toBe(200);
    const { chunks, parts } = await assemble(response.body!);
    expect(chunks.slice(-3)).toEqual([
      { type: "text-end", id: "text-1" },
      { type: "finish-step" },
      { type: "finish", finishReason: "stop" },
    ]);
    expect(parts).toEqual([{ type: "step-start" }, { type: "text", state: "done", text: "checking " }]);
  });

  it("retains a bare-stop prefix without manufacturing terminal events", async () => {
    const response = await fetchScenario("stream-transform-bare-stop");
    expect(response.status).toBe(200);
    const { chunks, parts } = await assemble(response.body!);
    expect(chunks.map(c => c.type)).toEqual(["start", "start-step", "text-start", "text-delta", "text-delta"]);
    expect(parts).toEqual([{ type: "step-start" }, { type: "text", state: "streaming", text: "checking " }]);
  });

  it("emits only an abort after a setup error hook cancels the caller", async () => {
    const response = await fetchScenario("stream-transform-setup-abort");
    expect(response.status).toBe(200);
    const { chunks, parts } = await assemble(response.body!);
    expect(chunks).toEqual([
      expect.objectContaining({ type: "start" }),
      { type: "abort", reason: "setup canceled by transform" },
    ]);
    expect(parts ?? []).toEqual([]);
  });

  it("assembles the prior tool step and buffered error when the continuation failure is filtered", async () => {
    const response = await fetchScenario("stream-transform-continuation-filtered");
    expect(response.status).toBe(200);
    const errors: unknown[] = [];
    const { chunks, parts } = await assemble(response.body!, error => errors.push(error));
    expect(chunks.map(c => c.type)).toEqual(["start", "start-step", "tool-input-available", "tool-output-available", "finish-step", "error"]);
    expect(chunks.at(-1)).toEqual({ type: "error", errorText: "An error occurred." });
    expect(errors).toHaveLength(1);
    expect(parts).toEqual([
      { type: "step-start" },
      expect.objectContaining({ type: "tool-lookup", toolCallId: "local-1", state: "output-available", output: { status: "done" } }),
    ]);
  });

  it("assembles the same content with the registered TypeScript SDK", async () => {
    const tools = {
      lookup: tool({ inputSchema: jsonSchema({ type: "object" }), execute: () => ({ status: "secret" }) }),
    };
    const result = streamText({
      model: new MockLanguageModelV4({
        doStream: {
          stream: new ReadableStream({
            start(controller) {
              controller.enqueue({ type: "text-start", id: "text-1" });
              controller.enqueue({ type: "text-delta", id: "text-1", delta: "check" });
              controller.enqueue({ type: "ping" });
              controller.enqueue({ type: "text-delta", id: "text-1", delta: "ing " });
              controller.enqueue({ type: "text-delta", id: "text-1", delta: "secret" });
              controller.enqueue({ type: "text-end", id: "text-1" });
              controller.enqueue({ type: "tool-call", toolCallId: "local-1", toolName: "lookup", input: "{}" });
              controller.enqueue({
                type: "finish",
                finishReason: { unified: "tool-calls", raw: undefined },
                usage: {
                  inputTokens: { total: undefined, noCache: undefined, cacheRead: undefined, cacheWrite: undefined },
                  outputTokens: { total: undefined, text: undefined, reasoning: undefined },
                },
              });
              controller.close();
            },
          }),
        },
      }),
      prompt: "Look up data.",
      tools,
      experimental_transform: [
        () => new TransformStream<TextStreamPart<typeof tools>, TextStreamPart<typeof tools>>({
          transform(part, controller) {
            if (part.type === "text-delta") {
              if (part.text !== "secret") controller.enqueue({ ...part, text: part.text.toUpperCase() });
            } else if (part.type === "tool-result" && part.dynamic !== true) {
              controller.enqueue({ ...part, output: { status: "redacted" } });
            } else {
              controller.enqueue(part);
            }
          },
        }),
        smoothStream({ delayInMs: null }),
      ],
    });
    assertTransformedMessage(await assemble(result.toUIMessageStreamResponse().body!));
  });
});
