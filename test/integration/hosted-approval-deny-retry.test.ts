import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { createOpenAI } from "@ai-sdk/openai";
import { validateTypes } from "@ai-sdk/provider-utils";
import {
  dynamicTool, InvalidToolApprovalError, jsonSchema, readUIMessageStream, stepCountIs, streamText, tool,
  uiMessageChunkSchema, type ModelMessage, type UIMessage, type UIMessageChunk,
} from "ai";
import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

type WireItem = Record<string, unknown>;
type WireStage = { input: WireItem[]; response: WireItem[] };
type WireRequest = { input: WireItem[]; tools: WireItem[] };
type Approval = [approvalId: string, dummyCallId: string];
type GoAttempt = { chunks: unknown[] };
type GoTrace = {
  requests: WireRequest[];
  approvals: Approval[];
  stages: GoAttempt[];
  rejected: GoAttempt[];
};
const stages: WireStage[] = JSON.parse(readFileSync(resolve(
  import.meta.dirname, "testserver/fixtures/responses-synthetic-hosted-deny-retry.json",
), "utf8"));
const baseURL = "https://responses.invalid/v1";
const hosted = "mcp.confirm_slot";
const a = "mcpr_approval_a";
const b = "mcpr_approval_b";
const localId = "call_local";
const finalId = "mcp_final";
const finalText = "Reservation confirmed.";
const input = { slot: "one" };
const localOutput = { reserved: "one" };
const hostedOutput = {
  type: "call", serverLabel: "calendar", name: "confirm_slot", arguments: JSON.stringify(input), output: "confirmed one",
};

function pendingApproval(chunks: UIMessageChunk[]): Approval {
  const pending = chunks.filter(chunk => chunk.type === "tool-approval-request");
  expect(pending).toHaveLength(1);
  return [pending[0].approvalId, pending[0].toolCallId];
}

async function assemble(chunks: UIMessageChunk[], previous?: UIMessage): Promise<UIMessage> {
  const stream = new ReadableStream<UIMessageChunk>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(chunk);
      controller.close();
    },
  });
  let assembled: UIMessage | undefined;
  for await (const message of readUIMessageStream({ stream, message: previous, terminateOnError: true })) {
    assembled = message;
  }
  expect(assembled).toBeDefined();
  return assembled!;
}

async function assertUI(chunks: UIMessageChunk[][], approvals: Approval[]) {
  expect(chunks).toHaveLength(3);
  const [first, second, terminal] = chunks;
  const [[approvalA, dummyA], [approvalB, dummyB]] = approvals;
  expect([approvalA, approvalB]).toStrictEqual([a, b]);
  expect([dummyA, dummyB].every(Boolean)).toBe(true);
  expect(new Set([dummyA, dummyB, a, b, "mcpr_item_a", "mcpr_item_b", localId, finalId]).size).toBe(8);
  expect(pendingApproval(first)).toStrictEqual(approvals[0]);
  expect(pendingApproval(second)).toStrictEqual(approvals[1]);
  expect(terminal.filter(chunk => chunk.type === "tool-approval-request")).toEqual([]);
  const outputIds = (parts: UIMessageChunk[]) => parts
    .filter(part => part.type === "tool-output-available").map(part => part.toolCallId);
  expect([outputIds(first), outputIds(second), outputIds(terminal)]).toStrictEqual([[localId], [], [finalId]]);
  expect(second.filter(chunk => chunk.type === "tool-output-denied")).toEqual([
    { type: "tool-output-denied", toolCallId: dummyA },
  ]);
  expect(terminal.find(chunk => chunk.type === "tool-output-available")).toMatchObject({
    toolCallId: finalId, output: hostedOutput, providerExecuted: true, providerMetadata: { openai: { itemId: finalId } },
  });
  expect(terminal.find(chunk => chunk.type === "tool-output-available")).not.toHaveProperty("preliminary", true);

  const pending = (id: string, approvalId: string) => ({
    type: "dynamic-tool", toolName: hosted, toolCallId: id, providerExecuted: true,
    state: "approval-requested", input, approval: { id: approvalId },
  });
  const local = { type: "tool-reserve", toolCallId: localId, state: "output-available", input, output: localOutput };
  const toolParts = (message: UIMessage) => message.parts.filter(part => part.type === "dynamic-tool" || part.type.startsWith("tool-"));
  const initial = await assemble(first);
  expect(toolParts(initial)).toMatchObject([local, pending(dummyA, a)]);
  expect(toolParts(initial)[0]).not.toHaveProperty("providerExecuted", true);
  const retry = await assemble(second, initial);
  const denied = { ...pending(dummyA, a), state: "output-denied" };
  expect(toolParts(retry)).toMatchObject([local, denied, pending(dummyB, b)]);
  for (const part of toolParts(retry).slice(1)) expect("output" in part ? part.output : undefined).toBeUndefined();
  const completed = await assemble(terminal, retry);
  expect(toolParts(completed)).toMatchObject([local, denied, pending(dummyB, b), {
    type: "dynamic-tool", toolName: hosted, toolCallId: finalId, providerExecuted: true,
    state: "output-available", input, output: hostedOutput,
  }]);
  for (const part of toolParts(completed).slice(1, 3)) expect("output" in part ? part.output : undefined).toBeUndefined();
  expect(completed.parts.filter(part => part.type === "text")).toMatchObject([{ text: finalText }]);
}

function assertRejected(chunks: UIMessageChunk[]) {
  expect(chunks.filter(chunk => chunk.type === "text-delta" || chunk.type === "tool-output-available" ||
    chunk.type === "tool-output-error" || chunk.type === "tool-input-available")).toEqual([]);
}

it("denies hosted MCP A beside a real local result, then completes only new approval B", async () => {
  expect(stages[2].response.filter(event => event.type === "response.output_item.done" &&
    (event.item as WireItem).type === "mcp_call")).toMatchObject([{
    item: { id: finalId, approval_request_id: b, status: "completed" },
  }]);
  const requests: WireRequest[] = [];
  let released = 0;
  let gateRejections = 0;
  const openai = createOpenAI({
    apiKey: "offline-test-key", baseURL,
    fetch: async (url, init) => {
      expect(String(url)).toBe(`${baseURL}/responses`);
      expect(init?.method).toBe("POST");
      expect(released).toBeLessThan(stages.length);
      const body = JSON.parse(String(init?.body));
      requests.push({ input: body.input, tools: body.tools });
      expect(body).toMatchObject({ stream: true, store: true });
      expect(body).not.toHaveProperty("previous_response_id");
      expect(body).not.toHaveProperty("conversation");
      try {
        expect(body.input).toStrictEqual(stages[released].input);
      } catch (error) {
        gateRejections++;
        throw error;
      }
      return new Response(stages[released++].response.map(event => `data: ${JSON.stringify(event)}\n\n`).join(""), {
        headers: { "Content-Type": "text/event-stream" },
      });
    },
  });
  let localExecutions = 0;
  let hostedExecutions = 0;
  const inputSchema = jsonSchema<{ slot: string }>({
    type: "object", properties: { slot: { type: "string" } }, required: ["slot"],
  });
  const tools = {
    MCP: openai.tools.mcp({ serverLabel: "calendar", serverUrl: "https://mcp.invalid", requireApproval: "always" }),
    reserve: tool({
      inputSchema,
      execute(data, { toolCallId }) {
        localExecutions++;
        expect(data).toStrictEqual(input);
        expect(toolCallId).toBe(localId);
        return localOutput;
      },
    }),
    [hosted]: dynamicTool({
      inputSchema,
      execute() {
        hostedExecutions++;
        throw new Error("hosted tool must not execute locally");
      },
    }),
  };
  const run = async (messages: ModelMessage[]) => {
    const result = streamText({
      model: openai.responses("gpt-5-mini"), messages, tools, activeTools: ["MCP", "reserve"],
      maxRetries: 0, stopWhen: stepCountIs(1), providerOptions: { openai: { store: true } },
      onError() {},

    });
    const chunks: UIMessageChunk[] = [];
    const errors: unknown[] = [];
    await result.toUIMessageStream({ generateMessageId: () => "mixed", onError: error => {
      errors.push(error);
      return String(error);
    } }).pipeTo(new WritableStream({ write: chunk => { chunks.push(chunk); } }));
    return { result, chunks, errors };
  };
  const decision = (history: ModelMessage[], approvalId: string, approved: boolean): ModelMessage[] => [...history, {
    role: "tool", content: [{ type: "tool-approval-response", approvalId, approved, providerExecuted: true }],
  }];

  const seed: ModelMessage[] = [{ role: "user", content: "Reserve and confirm slot one." }];
  const first = await run(seed);
  expect(first.errors).toEqual([]);
  const approvalA = pendingApproval(first.chunks);
  const afterA = decision([...seed, ...await first.result.responseMessages], approvalA[0], false);
  const second = await run(afterA);
  expect(second.errors).toEqual([]);
  const approvalB = pendingApproval(second.chunks);
  const afterB = [...afterA, ...await second.result.responseMessages];
  expect([requests.length, released]).toStrictEqual([2, 2]);

  const wrong = await run(decision(afterB, approvalB[1], true));
  expect(wrong.errors).toHaveLength(1);
  expect(InvalidToolApprovalError.isInstance(wrong.errors[0])).toBe(true);
  expect(wrong.errors[0]).toMatchObject({ approvalId: approvalB[1] });
  expect([requests.length, released, gateRejections]).toStrictEqual([2, 2, 0]);
  assertRejected(wrong.chunks);
  const stale = await run(decision(afterB, approvalA[0], true));
  expect(stale.errors).toHaveLength(1);
  expect([requests.length, released, gateRejections]).toStrictEqual([3, 2, 1]);
  expect(requests[2].input).toStrictEqual(stages[1].input);
  assertRejected(stale.chunks);
  expect([localExecutions, hostedExecutions]).toStrictEqual([1, 0]);

  const third = await run(decision(afterB, approvalB[0], true));
  expect(third.errors).toEqual([]);
  const positive = [first, second, third];
  for (const stage of positive) expect(await stage.result.steps).toHaveLength(1);
  const resultIds = await Promise.all(positive.map(async ({ result }) => (await result.toolResults).map(part => part.toolCallId)));
  expect(resultIds).toStrictEqual([[localId], [], [finalId]]);
  expect(await third.result.toolCalls).toMatchObject([{ toolCallId: finalId, toolName: hosted, providerExecuted: true, input }]);
  expect(await third.result.toolResults).toMatchObject([{
    toolCallId: finalId, toolName: hosted, providerExecuted: true, output: hostedOutput, providerMetadata: { openai: { itemId: finalId } },
  }]);
  expect(await third.result.finishReason).toBe("stop");
  expect(await third.result.text).toBe(finalText);
  expect([requests.length, released, localExecutions, hostedExecutions]).toStrictEqual([4, 3, 1, 0]);
  for (const request of requests) {
    expect(request.tools).toHaveLength(2);
    expect(request.tools).toEqual(expect.arrayContaining([
      expect.objectContaining({ type: "function", name: "reserve" }),
      expect.objectContaining({ type: "mcp", server_label: "calendar", server_url: "https://mcp.invalid", require_approval: "always" }),
    ]));
  }
  await assertUI(positive.map(stage => stage.chunks), [approvalA, approvalB]);

  const go = await fetchScenario("hosted-approval-deny-retry");
  expect(go.status, await go.clone().text()).toBe(200);
  const trace: GoTrace = await go.json();
  expect(trace.requests).toStrictEqual(requests);
  expect(trace).toMatchObject({ released, localExecutions, hostedExecutions, finish: "stop", text: finalText, resultIds: [...resultIds, [], []] });
  expect(trace.rejected).toHaveLength(2);
  const decode = ({ chunks }: GoAttempt) => Promise.all(chunks.map(value => validateTypes({ value, schema: uiMessageChunkSchema })));
  for (const attempt of trace.rejected) assertRejected(await decode(attempt));
  await assertUI(await Promise.all(trace.stages.map(decode)), trace.approvals);
});
