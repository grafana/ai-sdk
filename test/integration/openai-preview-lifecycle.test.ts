import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { createOpenAI } from "@ai-sdk/openai";
import { convertToModelMessages, stepCountIs, streamText, type ModelMessage, type UIMessage } from "ai";
import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { canonicalUI, json, readToolStateStream } from "./ui-tool-state-helpers.js";

const baseURL = "https://responses.invalid/v1";
const firstText = "Hello";
const followUp = "Continue after the image turn.";
const nextText = "Next turn completed.";
const nativeFixture = readFileSync(resolve(import.meta.dirname, "../conformance/openai/upstream/image-generation/input.chunks.txt"), "utf8").trimEnd().split("\n");
const synthetic = JSON.parse(readFileSync(resolve(import.meta.dirname, "testserver/fixtures/openai-preview-lifecycle.json"), "utf8")) as {
  previewOnly: NativeEvent[];
  nextTurn: NativeEvent[];
};

type NativeEvent = { type: string; item_id?: string; partial_image_b64?: string; item?: { type: string; id: string; result?: string } };
type NativeRequest = { input: { type?: string; role?: string; id?: string; content?: unknown }[]; tools: unknown[]; stream: boolean; store: boolean; previous_response_id?: unknown; conversation?: unknown };
type Result = { toolCallId: string; toolName: string; output: unknown; providerExecuted?: boolean; preliminary?: boolean };
type Call = { toolCallId: string; toolName: string; providerExecuted?: boolean; input: unknown };
type GoHistory = { role: string; content: { type: string }[] }[];
type GoTrace = {
  stream: { calls: { ToolCallID: string; ToolName: string; ProviderExecuted: boolean; Input: unknown }[]; results: { ToolCallID: string; ToolName: string; ProviderExecuted: boolean; Output: unknown; Preliminary: boolean }[]; aborted: boolean; finished: boolean };
  sse: string;
  assistant: UIMessage;
  requests: NativeRequest[];
  localExecutions: number;
  nextText: string;
  nextFinish: string;
  stepResults: Result[];
  contentResults: Result[];
  responseMessages: GoHistory;
  restoredMessages: GoHistory;
};

function nativeExpectation(request: NativeRequest, stage: number, itemId: string, abort: boolean, previewPayload: string) {
  expect(request).toMatchObject({ stream: true, store: true, tools: [{ type: "image_generation" }] });
  expect(request.tools).toHaveLength(1);
  expect(request).not.toHaveProperty("previous_response_id");
  expect(request).not.toHaveProperty("conversation");
  expect(request.input.filter(item => item.type !== "item_reference" &&
    !((item.type === undefined || item.type === "message") && (item.role === "user" || item.role === "assistant")),
  )).toEqual([]);
  expect(request.input.filter(item => item.role === "user").map(item => item.content)).toStrictEqual(
    (stage === 0 ? [firstText] : [firstText, followUp]).map(text => [{ type: "input_text", text }]),
  );
  const imageReferences = request.input.filter(item => item.type === "item_reference" && item.id?.startsWith("ig_"));
  expect(imageReferences).toStrictEqual(stage === 0 || abort ? [] : [{ type: "item_reference", id: itemId }]);
  if (stage === 1 && !abort) {
    const userTurns = request.input.filter(item => item.role === "user");
    const referenceIndex = request.input.indexOf(imageReferences[0]);
    expect(referenceIndex).toBeGreaterThan(request.input.indexOf(userTurns[0]));
    expect(referenceIndex).toBeLessThan(request.input.indexOf(userTurns[1]));
  }
  expect(JSON.stringify(request.input)).not.toContain(previewPayload);
}

function sse(lines: string[]) {
  return lines.map(line => `data: ${line}\n\n`).join("");
}

function assertFinalModelHistory(history: GoHistory | ModelMessage[], itemId: string, output: unknown, abort = false) {
  const toolParts = history.flatMap(({ role, content }) => Array.isArray(content)
    ? content.filter(part => part.type === "tool-call" || part.type === "tool-result").map(part => ({ role, part }))
    : []);
  if (abort) {
    expect(toolParts).toEqual([]);
  } else {
    expect(toolParts).toMatchObject([
      { role: "assistant", part: { type: "tool-call", toolCallId: itemId, toolName: "generateImage", providerExecuted: true, input: {} } },
      { role: "assistant", part: { type: "tool-result", toolCallId: itemId, toolName: "generateImage", output: { type: "json", value: output } } },
    ]);
  }
}

it.each([
  { name: "exact-tag preview → terminal → persisted turn", abort: false },
  { name: "synthetic preview → abort → opt-in filtered persisted turn", abort: true },
])("carries only terminal provider-owned image results into a new request: $name", async ({ abort }) => {
  const events = abort ? synthetic.previewOnly : nativeFixture.map(line => JSON.parse(line) as NativeEvent);
  const previews = events.filter(event => event.type === "response.image_generation_call.partial_image");
  const finals = events.filter(event => event.type === "response.output_item.done" && event.item?.type === "image_generation_call");
  expect(previews).toHaveLength(1);
  expect(finals).toHaveLength(abort ? 0 : 1);
  const { item_id: itemId, partial_image_b64: payload } = previews[0];
  if (!itemId || !payload) throw new Error("missing native preview ID or payload");
  if (!abort) expect(finals[0].item).toMatchObject({ id: itemId, result: payload });
  const output = { result: payload };
  const initial = abort ? sse(synthetic.previewOnly.map(event => JSON.stringify(event))) : sse(nativeFixture);
  const requests: NativeRequest[] = [];
  const openai = createOpenAI({
    apiKey: "offline-test-key", baseURL,
    fetch: async (url, init) => {
      const stage = requests.length;
      expect(String(url)).toBe(`${baseURL}/responses`);
      expect(init?.method).toBe("POST");
      expect(stage).toBeLessThan(2);
      const request = JSON.parse(String(init?.body)) as NativeRequest;
      requests.push(request);
      nativeExpectation(request, stage, itemId, abort, payload);
      const body = stage === 0 && abort ? new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new TextEncoder().encode(initial));
          init?.signal?.addEventListener("abort", () => controller.error(init.signal?.reason), { once: true });
        },
      }) : stage === 0 ? initial : sse(synthetic.nextTurn.map(event => JSON.stringify(event)));
      return new Response(body, { headers: { "content-type": "text/event-stream" } });
    },
  });
  let localExecutions = 0;
  const tools = {
    generateImage: {
      ...openai.tools.imageGeneration({}),
      execute: () => {
        localExecutions++;
        return { result: "unexpected local image" };
      },
    },
  };
  const start = (messages: ModelMessage[], abortSignal?: AbortSignal) => streamText({
    model: openai.responses("gpt-5-nano"), messages, tools, abortSignal, maxRetries: 0, stopWhen: stepCountIs(2),
    providerOptions: { openai: { store: true } },
  });
  const cancellation = new AbortController();
  const firstSignal = AbortSignal.any([cancellation.signal, AbortSignal.timeout(4000)]);
  const first = start([{ role: "user", content: firstText }], firstSignal);
  const calls: Call[] = [];
  const results: Result[] = [];
  let aborted = false;
  let finished = false;
  for await (const part of first.fullStream) {
    if (part.type === "error") throw part.error;
    if (part.type === "tool-call") calls.push(part);
    if (part.type === "tool-result") {
      results.push(part);
      if (abort && part.preliminary && !firstSignal.aborted) cancellation.abort();
    }
    if (part.type === "abort") aborted = true;
    if (part.type === "finish") finished = true;
  }
  expect(requests).toHaveLength(1);
  expect({ aborted, finished, cancelledAfterPreview: cancellation.signal.aborted }).toEqual({
    aborted: abort, finished: !abort, cancelledAfterPreview: abort,
  });
  const assertToolStream = (calls: Call[], results: Result[]) => {
    const call = { toolCallId: itemId, toolName: "generateImage", providerExecuted: true };
    expect(calls).toMatchObject([{ ...call, input: {} }]);
    expect(results).toMatchObject(abort ? [{ ...call, output, preliminary: true }] : [{ ...call, output, preliminary: true }, { ...call, output }]);
    if (!abort) expect(results[1].preliminary).not.toBe(true);
  };
  assertToolStream(calls, results);
  const assertTerminal = (stepResults: Result[], contentResults: Result[], responseMessages: GoHistory | ModelMessage[]) => {
    for (const results of [stepResults, contentResults]) {
      expect(results).toMatchObject([{ toolCallId: itemId, toolName: "generateImage", output, providerExecuted: true }]);
      expect(results[0].preliminary).not.toBe(true);
    }
    assertFinalModelHistory(responseMessages, itemId, output);
  };
  if (!abort) {
    const steps = await first.steps;
    expect(steps).toHaveLength(1);
    assertTerminal(steps[0].toolResults, steps[0].content.filter(part => part.type === "tool-result"), await first.responseMessages);
  }

  const assertUI = ({ chunks, snapshots }: Awaited<ReturnType<typeof readToolStateStream>>) => {
    const toolChunks = chunks.filter(c => c.type === "tool-input-available" || c.type === "tool-output-available");
    const owned = { toolCallId: itemId, providerExecuted: true };
    const preview = { type: "tool-output-available", ...owned, output, preliminary: true };
    expect(toolChunks).toMatchObject([
      { type: "tool-input-available", ...owned, toolName: "generateImage", input: {} }, preview,
      ...abort ? [] : [{ type: "tool-output-available", ...owned, output }],
    ]);
    if (!abort) expect(toolChunks[2]).not.toHaveProperty("preliminary");
    expect(chunks.filter(c => c.type === "error" || c.type === "tool-output-error")).toEqual([]);
    expect(chunks.filter(c => c.type === "abort")).toHaveLength(abort ? 1 : 0);
    expect(chunks.filter(c => c.type === "finish")).toHaveLength(abort ? 0 : 1);
    const previewSnapshot = snapshots.find(message => message.parts.some(part =>
      "preliminary" in part && part.preliminary === true && part.toolCallId === itemId,
    ));
    expect(previewSnapshot?.parts.filter(part => "toolCallId" in part)).toMatchObject([
      { type: "tool-generateImage", ...owned, state: "output-available", output, preliminary: true },
    ]);
    const assistant = snapshots.at(-1);
    if (!assistant) throw new Error("missing assembled assistant message");
    const parts = assistant.parts.filter(part => "toolCallId" in part);
    expect(parts).toMatchObject([{ type: "tool-generateImage", ...owned, input: {}, output, state: "output-available" }]);
    expect("preliminary" in parts[0] && parts[0].preliminary === true).toBe(abort);
    return assistant;
  };
  const assistant = assertUI(await readToolStateStream(first.toUIMessageStreamResponse({ generateMessageId: () => "assistant-image" })));
  const uiMessages: UIMessage[] = json([
    { id: "user-start", role: "user", parts: [{ type: "text", text: firstText }] }, assistant,
    { id: "user-next", role: "user", parts: [{ type: "text", text: followUp }] },
  ]);
  const restoredMessages = await convertToModelMessages(uiMessages, abort ? { ignoreIncompleteToolCalls: true } : undefined);
  assertFinalModelHistory(restoredMessages, itemId, output, abort);
  const second = start(restoredMessages);
  expect(await second.text).toBe(nextText);
  expect(await second.finishReason).toBe("stop");
  expect(requests).toHaveLength(2);
  expect(localExecutions).toBe(0);

  const resp = await fetchScenario(`openai-preview-lifecycle${abort ? "?abort=1" : ""}`, { signal: AbortSignal.timeout(8000) });
  expect(resp.status, await resp.clone().text()).toBe(200);
  const go = await resp.json() as GoTrace;
  expect(go.stream).toMatchObject({ aborted: abort, finished: !abort });
  assertToolStream(
    go.stream.calls.map(p => ({ toolCallId: p.ToolCallID, toolName: p.ToolName, input: p.Input, providerExecuted: p.ProviderExecuted })),
    go.stream.results.map(p => ({ toolCallId: p.ToolCallID, toolName: p.ToolName, output: p.Output, providerExecuted: p.ProviderExecuted, preliminary: p.Preliminary })),
  );
  if (!abort) assertTerminal(go.stepResults, go.contentResults, go.responseMessages);
  const fromGoSSE = assertUI(await readToolStateStream(new Response(go.sse)));
  expect(fromGoSSE.id).toBe(go.assistant.id);
  expect(canonicalUI([{ ...fromGoSSE, parts: fromGoSSE.parts.filter(part => "toolCallId" in part) }])).toEqual(
    canonicalUI([{ ...go.assistant, parts: go.assistant.parts.filter(part => "toolCallId" in part) }]),
  );
  assertFinalModelHistory(go.restoredMessages, itemId, output, abort);
  expect(go.requests).toHaveLength(2);
  go.requests.forEach((request, stage) => nativeExpectation(request, stage, itemId, abort, payload));
  expect(go).toMatchObject({ localExecutions: 0, nextText, nextFinish: "stop" });
}, 12000);
