import { describe, it, expect } from "vitest";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import {
  uiMessageChunkSchema,
  readUIMessageStream,
  type UIMessage,
  type UIMessageChunk,
} from "ai";
import { fetchScenario } from "./helpers.js";

async function readScenarioMessages(
  name: string,
  onChunk?: (chunk: UIMessageChunk) => void,
): Promise<UIMessage[]> {
  const res = await fetchScenario(name);
  expect(res.status).toBe(200);

  const parseStream = parseJsonEventStream({
    stream: res.body!,
    schema: uiMessageChunkSchema,
  });

  const chunkStream = new ReadableStream<UIMessageChunk>({
    async start(controller) {
      const reader = parseStream.getReader();
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        if (!value.success) {
          controller.error(value.error);
          return;
        }
        onChunk?.(value.value);
        controller.enqueue(value.value);
      }
      controller.close();
    },
  });

  const messages: UIMessage[] = [];
  for await (const message of readUIMessageStream({
    stream: chunkStream,
    terminateOnError: true,
  })) {
    messages.push(message);
  }
  return messages;
}

describe("SSE message assembly", () => {
  it("simple-text chunks assemble into a valid UIMessage", async () => {
    const messages = await readScenarioMessages("simple-text");
    expect(messages.length).toBeGreaterThanOrEqual(1);

    const lastMessage = messages[messages.length - 1];
    expect(lastMessage.role).toBe("assistant");
    expect(lastMessage.parts).toBeDefined();

    const textParts = lastMessage.parts.filter(part => part.type === "text");
    expect(textParts.length).toBeGreaterThanOrEqual(1);

    const fullText = textParts.map(part => part.text).join("");
    expect(fullText).toBe("Hello, world!");
  });

  it("removes provider pings without disturbing text assembly", async () => {
    const chunks: UIMessageChunk[] = [];
    const messages = await readScenarioMessages("simple-text-with-ping", chunk => chunks.push(chunk));

    expect(chunks.map(chunk => chunk.type)).toEqual([
      "start", "start-step", "text-start", "text-delta", "text-delta",
      "text-end", "finish-step", "finish",
    ]);
    expect(messages.at(-1)?.parts).toEqual([
      { type: "step-start" },
      { type: "text", text: "Hello, world!", state: "done" },
    ]);
  });

  it("assembles interleaved text when a precise partial flushes its buffered delta", async () => {
    const deltas: Extract<UIMessageChunk, { type: "text-delta" }>[] = [];
    const messages = await readScenarioMessages("partial-output-equality", chunk => {
      if (chunk.type === "text-delta") deltas.push(chunk);
    });
    expect(deltas).toEqual([
      { type: "text-delta", id: "text-1", delta: '{"n":9007199254740992' },
      { type: "text-delta", id: "text-1", delta: ',"n":9007199254740993' },
      { type: "text-delta", id: "text-2", delta: "note" },
      { type: "text-delta", id: "text-1", delta: "}" },
    ]);
    expect(messages.at(-1)?.parts.filter(part => part.type === "text")).toMatchObject([
      { text: '{"n":9007199254740992,"n":9007199254740993}', state: "done" },
      { text: "note", state: "done" },
    ]);
  });

  it("preserves reasoning block IDs in assembled messages", async () => {
    const messages = await readScenarioMessages("reasoning");
    const lastMessage = messages[messages.length - 1];
    const reasoning = lastMessage.parts.filter(part => part.type === "reasoning");

    expect(reasoning).toEqual([
      {
        type: "reasoning",
        id: "reasoning-1",
        text: "First thought.",
        state: "done",
        providerMetadata: undefined,
      },
      {
        type: "reasoning",
        id: "reasoning-2",
        text: "Second thought.",
        state: "done",
        providerMetadata: undefined,
      },
    ]);
  });

  it("assembles a message terminated by a length finish reason", async () => {
    const messages = await readScenarioMessages("finish-reason-length");
    const lastMessage = messages[messages.length - 1];
    const text = lastMessage.parts.find((part) => part.type === "text");

    expect(text).toMatchObject({
      type: "text",
      text: "Partial response",
    });
  });

  it("merges metadata-only text deltas into the assembled text part", async () => {
    const messages = await readScenarioMessages("text-metadata-only-delta");
    const lastMessage = messages[messages.length - 1];
    const text = lastMessage.parts.find((part) => part.type === "text");

    expect(text).toMatchObject({
      type: "text",
      text: '{"value":"ok"}',
      providerMetadata: { test: { signature: "test-signature" } },
    });
  });

  it("assembles invalid provider tool errors into output-error state", async () => {
    const messages = await readScenarioMessages("invalid-provider-tool");
    const lastMessage = messages[messages.length - 1];
    const tool = lastMessage.parts.find(
      (part) => part.type === "tool-web_search" && part.toolCallId === "search-1",
    );

    expect(tool).toMatchObject({
      type: "tool-web_search",
      toolCallId: "search-1",
      state: "output-error",
      input: {},
      providerExecuted: true,
      errorText:
        '{"type":"web_search_tool_result_error","errorCode":"invalid_tool_input"}',
    });
  });

  it("preserves custom provider content", async () => {
    const messages = await readScenarioMessages("provider-tool-metadata");
    const lastMessage = messages[messages.length - 1];
    const custom = lastMessage.parts.find((part) => part.type === "custom");

    expect(custom).toEqual({
      type: "custom",
      kind: "openai.compaction",
      providerMetadata: {
        openai: { itemId: "cmp-1", encryptedContent: "encrypted" },
      },
    });
  });

  it("preserves document source filenames", async () => {
    const messages = await readScenarioMessages("source-document");
    const lastMessage = messages[messages.length - 1];
    const source = lastMessage.parts.find(
      (part) => part.type === "source-document",
    );

    expect(source).toMatchObject({
      type: "source-document",
      sourceId: "source-1",
      mediaType: "application/pdf",
      title: "Financial Report",
      filename: "financial-report.pdf",
      providerMetadata: {citation:{startPageNumber:1}},
    });
    expect(lastMessage.parts.filter(part=>part.type==="source-url")).toEqual([
      {type:"source-url",sourceId:"source-2",url:"https://example.com",title:"URL",providerMetadata:{citation:{index:0}}},
    ]);
    expect(lastMessage.parts.find(part=>part.type==="source-document" && part.sourceId==="source-3")).toMatchObject({
      type:"source-document",sourceId:"source-3",mediaType:"text/plain",title:"",
    });
  });
});
