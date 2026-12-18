import { describe, expect, it } from "vitest";
import { jsonSchema, streamText, tool } from "ai";
import { MockLanguageModelV4 } from "ai/test";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

const callId = "local-1";
const timeoutMs = 250;

function upstreamStream() {
  const model = new MockLanguageModelV4({
    doStream: async () => ({
      stream: new ReadableStream({
        start(controller) {
          controller.enqueue({ type: "tool-call", toolCallId: callId, toolName: "lookup", input: "{}" });
          controller.enqueue({
            type: "finish",
            finishReason: { unified: "tool-calls", raw: undefined },
            usage: {
              inputTokens: { total: 0, noCache: 0, cacheRead: undefined, cacheWrite: undefined },
              outputTokens: { total: 0, text: 0, reasoning: undefined },
            },
          });
          controller.close();
        },
      }),
    }),
  });
  return streamText({
    model,
    prompt: "Look up data.",
    timeout: { totalMs: 3_000, toolMs: timeoutMs },
    tools: {
      lookup: tool({
        inputSchema: jsonSchema({ type: "object" }),
        execute: async function* (_, { abortSignal }) {
          if (!abortSignal) throw new Error("missing tool signal");
          yield { status: "loading" };
          if (!abortSignal.aborted) {
            await new Promise<void>(resolve => {
              abortSignal.addEventListener("abort", () => resolve(), { once: true });
            });
          }
          throw abortSignal.reason;
        },
      }),
    },
  }).toUIMessageStreamResponse();
}

describe("local tool execution deadline", () => {
  it.each([
    ["Go SDK", () => fetchScenario("tool-execution-deadline"), /^context deadline exceeded$/],
    ["pinned TypeScript SDK", upstreamStream, /timeout/i],
  ] as const)("%s preserves preliminary output then emits a tool error, not an abort", async (_, respond, timeoutError) => {
    const response = await respond();
    expect(response.status).toBe(200);
    const { chunks, snapshots } = await readToolStateStream(response);
    const message = snapshots.at(-1);

    const outputs = chunks.filter(chunk => chunk.type === "tool-output-available" || chunk.type === "tool-output-error");
    expect(outputs).toEqual([
      { type: "tool-output-available", toolCallId: callId, output: { status: "loading" }, preliminary: true },
      { type: "tool-output-error", toolCallId: callId, errorText: expect.stringMatching(timeoutError) },
    ]);
    expect(chunks.some(chunk => chunk.type === "abort")).toBe(false);
    expect(chunks.at(-1)?.type).toBe("finish");
    expect(message?.parts).toContainEqual(expect.objectContaining({
      type: "tool-lookup", toolCallId: callId, input: {}, state: "output-error", errorText: expect.stringMatching(timeoutError),
    }));
  });
});
