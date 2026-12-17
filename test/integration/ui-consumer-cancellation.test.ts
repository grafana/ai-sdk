import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { useChat } from "@ai-sdk/react";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { DefaultChatTransport, readUIMessageStream, uiMessageChunkSchema, type UIMessageChunk } from "ai";
import { afterEach, describe, expect, it } from "vitest";
import { getServerUrl } from "./helpers.js";

afterEach(cleanup);

function scenarioUrl(id: string) {
  return `${getServerUrl()}/scenario/consumer-cancellation?id=${id}`;
}

async function expectConsumerCancellation(id: string) {
  const response = await fetch(`${scenarioUrl(id)}&status=1`, { method: "POST", signal: AbortSignal.timeout(5000) });
  expect(response.ok).toBe(true);
  const state = await response.json();
  expect(state).toMatchObject({
    isCancelled: true,
    isAborted: false,
    producerExited: true,
    responseMessage: {
      id: "consumer-message",
      parts: [{ type: "text", text: "Partial response" }],
    },
  });
}

describe("composed UI consumer cancellation", () => {
  it("keeps schema-valid partial chunks and reports server cleanup after reader cancellation", async () => {
    const id = "schema";
    const response = await fetch(scenarioUrl(id), { method: "POST" });
    const reader = parseJsonEventStream({ stream: response.body!, schema: uiMessageChunkSchema }).getReader();
    const chunks: UIMessageChunk[] = [];
    for (let i = 0; i < 3; i++) {
      const part = await reader.read();
      expect(part.done).toBe(false);
      expect(part.value?.success).toBe(true);
      if (part.value?.success) chunks.push(part.value.value);
    }
    expect(chunks.map(chunk => chunk.type)).toEqual(["start", "text-start", "text-delta"]);
    await reader.cancel();
    reader.releaseLock();
    let message;
    for await (const next of readUIMessageStream({ stream: ReadableStream.from(chunks) })) message = next;
    expect(message?.parts).toContainEqual(expect.objectContaining({ type: "text", text: "Partial response" }));
    await expectConsumerCancellation(id);
  });

  it("useChat stop keeps partial output and reports consumer cancellation to Go", async () => {
    const id = "react";
    const { result } = renderHook(() => useChat({
      transport: new DefaultChatTransport({ api: scenarioUrl(id) }),
    }));
    let sending!: Promise<void>;
    act(() => { sending = result.current.sendMessage({ text: "hello" }); });
    await waitFor(() => {
      expect(result.current.status).toBe("streaming");
      expect(result.current.messages.at(-1)?.parts).toContainEqual(expect.objectContaining({ type: "text", text: "Partial response" }));
    });
    await act(async () => { await result.current.stop(); await sending; });
    expect(result.current.status).toBe("ready");
    expect(result.current.error).toBeUndefined();
    expect(result.current.messages.at(-1)?.parts).toContainEqual(expect.objectContaining({ type: "text", text: "Partial response" }));
    await expectConsumerCancellation(id);
  });
});
