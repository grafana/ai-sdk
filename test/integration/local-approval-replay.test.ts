import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import {
  convertToModelMessages, getToolName, isToolUIPart, readUIMessageStream,
  simulateReadableStream, stepCountIs, tool, ToolLoopAgent, uiMessageChunkSchema,
  type ModelMessage, type UIMessage, type UIMessageChunk,
} from "ai";
import { MockLanguageModelV4 } from "ai/test";
import { expect, it } from "vitest";
import { z } from "zod";
import { fetchScenario } from "./helpers.js";

const question = "Read stock and reserve inventory.";
const denial = "Leave this stock unreserved.";
const user: UIMessage = { id: "inventory-user", role: "user", parts: [{ type: "text", text: question }] };
const read = { toolCallId: "call_read", input: { sku: "read-widget" } };
const reserve = { toolCallId: "call_reserve", input: { sku: "reserve-widget" } };
const readOutput = "7 available";
const reserveOutput = "reservation R1";
const readCall = { type: "tool-call", toolName: "read_inventory", ...read } as const;
const reserveCall = { type: "tool-call", toolName: "reserve_inventory", ...reserve } as const;
const readResult = { type: "tool-result", toolName: readCall.toolName, toolCallId: read.toolCallId,
  output: { type: "text", value: readOutput } };
const reserveResult = { type: "tool-result", toolName: reserveCall.toolName, toolCallId: reserve.toolCallId,
  output: { type: "text", value: reserveOutput } };
const deniedResult = { ...reserveResult, output: { type: "execution-denied", reason: denial } };
const userPrompt = { role: "user", content: [{ type: "text", text: question }] };

function inventoryPrompt(stage: Stage) {
  if (stage === "pending") return [userPrompt];
  return [userPrompt, { role: "assistant", content: [readCall, reserveCall] }, {
    role: "tool", content: [readResult, stage === "deny" ? deniedResult : reserveResult],
  }];
}

type Stage = "pending" | "approve" | "deny" | "replay";
type Execution = typeof read;
const beforeModel = (stage: Stage) => stage === "approve" ? [reserve] : [];
const reply = (stage: Stage) => ({ pending: "", approve: "Stock reserved.", deny: "No reservation made.", replay: "Existing reservation retained." })[stage];
const finish = (stage: Stage) => stage === "pending" ? "tool-calls" : "stop";
const persisted = <T,>(value: T): T => JSON.parse(JSON.stringify(value));

async function assemble(chunks: UIMessageChunk[], initial?: UIMessage): Promise<UIMessage> {
  let last: UIMessage | undefined;
  for await (const message of readUIMessageStream({ stream: simulateReadableStream({ chunks }), message: initial && persisted(initial), terminateOnError: true })) {
    last = message;
  }
  if (!last) throw new Error("no assembled UI message");
  return last;
}

function resolvedPrefix(chunks: UIMessageChunk[]) {
  const output = chunks.findIndex(chunk => chunk.type === "tool-output-available" && chunk.toolCallId === reserve.toolCallId);
  return output < 0 ? undefined : chunks.slice(0, output + 1);
}

function comparableUI(ui: UIMessage) {
  const copy = persisted(ui);
  for (const part of copy.parts.filter(isToolUIPart)) {
    if (part.type !== "dynamic-tool" && "toolName" in part) {
      expect(part.toolName).toBe(getToolName(part));
      delete part.toolName;
    }
  }
  return copy;
}

type Trace = {
  prompt: unknown;
  appHistory: ModelMessage[];
  calls: number;
  executions: Execution[];
  text: string;
  finish: string;
};

type Run = Trace & {
  ui: UIMessage;
  checkpoint?: UIMessage;
  chunks: UIMessageChunk[];
};

async function runGo(stage: Stage, messages: UIMessage[]): Promise<Run> {
  const response = await fetchScenario("local-approval-replay", {
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ messages, wantPrompt: inventoryPrompt(stage), wantAtCall: beforeModel(stage), reply: reply(stage) }),
  });
  const raw = await response.text();
  expect(response.status, `Go ${stage}: ${raw}`).toBe(200);
  const trace: Trace & { sse: string; ui: UIMessage; checkpoint: UIMessage | null } = JSON.parse(raw);
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({ stream: new Response(trace.sse).body!, schema: uiMessageChunkSchema })) {
    if (!parsed.success) throw parsed.error;
    chunks.push(parsed.value);
  }
  const initial = messages.at(-1)?.role === "assistant" ? messages.at(-1) : undefined;
  expect(comparableUI(trace.ui)).toEqual(comparableUI(await assemble(chunks, initial)));
  const prefix = resolvedPrefix(chunks);
  expect(trace.checkpoint && comparableUI(trace.checkpoint)).toEqual(prefix ? comparableUI(await assemble(prefix, initial)) : null);
  return { ...trace, executions: trace.executions ?? [], checkpoint: trace.checkpoint ?? undefined, chunks };
}

async function runVercel(stage: Stage, messages: UIMessage[]): Promise<Run> {
  const executions: Execution[] = [];
  const inputSchema = z.object({ sku: z.string() });
  const tools = {
    read_inventory: tool({ inputSchema, execute(input, { toolCallId }) {
      executions.push({ toolCallId, input });
      return readOutput;
    } }),
    reserve_inventory: tool({ inputSchema, needsApproval: true, execute(input, { toolCallId }) {
      executions.push({ toolCallId, input });
      return reserveOutput;
    } }),
  };
  const usage = {
    inputTokens: { total: undefined, noCache: undefined, cacheRead: undefined, cacheWrite: undefined },
    outputTokens: { total: undefined, text: undefined, reasoning: undefined },
  };
  let calls = 0;
  let prompt: unknown;
  const model = new MockLanguageModelV4({ doStream: async (options) => {
    expect(++calls, `Vercel ${stage} model calls`).toBe(1);
    expect(executions, `Vercel ${stage} executions before model call`).toEqual(beforeModel(stage));
    prompt = persisted(options.prompt);
    expect(prompt, `Vercel ${stage} model prompt`).toEqual(inventoryPrompt(stage));
    const parts = stage === "pending" ? [
      { ...readCall, input: JSON.stringify(read.input) },
      { ...reserveCall, input: JSON.stringify(reserve.input) },
    ] as const : [
      { type: "text-start", id: "inventory-text" },
      { type: "text-delta", id: "inventory-text", delta: reply(stage) },
      { type: "text-end", id: "inventory-text" },
    ] as const;
    return { stream: simulateReadableStream({ chunks: [
      ...parts, { type: "finish", finishReason: { unified: finish(stage), raw: undefined }, usage } as const,
    ] }) };
  } });
  const appHistory = await convertToModelMessages(messages, { tools });
  const agent = new ToolLoopAgent({ model, tools, stopWhen: stepCountIs(3), maxRetries: 0 });
  const result = await agent.stream({ messages: appHistory });
  const chunks: UIMessageChunk[] = [];
  for await (const chunk of result.toUIMessageStream({ originalMessages: persisted(messages), onError: error => String(error) })) {
    chunks.push(chunk);
  }
  const initial = messages.at(-1)?.role === "assistant" ? messages.at(-1) : undefined;
  const ui = await assemble(chunks, initial);
  const prefix = resolvedPrefix(chunks);
  const checkpoint = prefix && await assemble(prefix, initial);
  return { appHistory, prompt, calls, executions, ui, checkpoint, chunks, text: await result.text, finish: await result.finishReason };
}

function toolPart(ui: UIMessage, name: string) {
  const parts = ui.parts.filter(isToolUIPart).filter(part => getToolName(part) === name);
  expect(parts).toHaveLength(1);
  return parts[0];
}

function inspect(run: Run, stage: Stage, approvalId?: string) {
  expect(run.calls).toBe(1);
  expect(run.prompt).toEqual(inventoryPrompt(stage));
  expect(run.executions).toEqual(stage === "pending" ? [read] : beforeModel(stage));
  expect(run.finish).toBe(finish(stage));
  expect(run.text).toBe(reply(stage));
  expect(run.chunks.filter(chunk => chunk.type === "finish")).toEqual([{ type: "finish", finishReason: finish(stage) }]);
  const text = run.ui.parts.filter(part => part.type === "text").map(part => part.text);
  expect(text).toEqual(stage === "pending" ? [] : [reply(stage)]);
  expect(toolPart(run.ui, readCall.toolName)).toMatchObject({ ...read, state: "output-available", output: readOutput });
  const reserved = toolPart(run.ui, reserveCall.toolName);
  const outputs = run.chunks.filter(chunk => chunk.type === "tool-output-available" || chunk.type === "tool-output-denied");
  const requests = run.chunks.filter(chunk => chunk.type === "tool-approval-request");
  if (stage === "pending") {
    expect(reserved).toMatchObject({ ...reserve, state: "approval-requested" });
    const approval = reserved.approval;
    expect(approval?.id).toBeTruthy();
    expect(approval?.id).not.toBe(read.toolCallId);
    expect(approval?.id).not.toBe(reserve.toolCallId);
    expect(approval?.approved).toBeUndefined();
    expect(requests).toEqual([{ type: "tool-approval-request", approvalId: approval?.id, toolCallId: reserve.toolCallId }]);
    expect(outputs).toMatchObject([{ type: "tool-output-available", toolCallId: read.toolCallId, output: readOutput }]);
  } else {
    expect(requests).toEqual([]);
    expect(run.appHistory.flatMap(message => message.role === "assistant" && typeof message.content !== "string" ?
      message.content.filter(part => part.type === "tool-approval-request") : [])).toMatchObject([
      { type: "tool-approval-request", toolCallId: reserve.toolCallId, approvalId },
    ]);
    const tail = run.appHistory.at(-1);
    expect(tail?.role).toBe("tool");
    expect(tail?.content).toMatchObject([
      readResult, { type: "tool-approval-response", approvalId, approved: stage !== "deny", ...(stage === "deny" ? { reason: denial } : {}) },
      ...(stage === "replay" ? [reserveResult] : stage === "deny" ? [deniedResult] : []),
    ]);
    expect(reserved).toMatchObject({ ...reserve, approval: { id: approvalId, approved: stage !== "deny" } });
    if (stage === "deny") {
      expect(reserved).toMatchObject({ state: "output-denied", approval: { reason: denial } });
      expect(outputs).toEqual([{ type: "tool-output-denied", toolCallId: reserve.toolCallId }]);
    } else {
      expect(reserved).toMatchObject({ state: "output-available", output: reserveOutput });
      expect(outputs).toMatchObject(stage === "replay" ? [] : [
        { type: "tool-output-available", toolCallId: reserve.toolCallId, output: reserveOutput },
      ]);
    }
  }
  return reserved;
}

it("resumes local approval with an executed sibling and replays the real completed output", async () => {
  async function exercise(runStage: typeof runGo) {
    const pending = await runStage("pending", [user]);
    const approvalId = inspect(pending, "pending").approval!.id;
    async function respond(decision: "approve" | "deny") {
      const snapshot = persisted(pending.ui);
      const decided = toolPart(snapshot, reserveCall.toolName);
      Object.assign(decided, {
        state: "approval-responded",
        approval: { ...decided.approval, approved: decision === "approve", ...(decision === "deny" ? { reason: denial } : {}) },
      });
      const resumed = await runStage(decision, [user, snapshot]);
      inspect(resumed, decision, approvalId);
      expect(resumed.ui.id).toBe(pending.ui.id);
      return resumed;
    }
    const approved = await respond("approve");
    const denied = await respond("deny");
    if (!approved.checkpoint) throw new Error("no resolved UI checkpoint before terminal text");
    expect(approved.checkpoint.parts.filter(part => part.type === "text")).toEqual([]);
    const replay = await runStage("replay", [user, persisted(approved.checkpoint)]);
    inspect(replay, "replay", approvalId);
    expect(replay.ui.id).toBe(pending.ui.id);
    expect([...pending.executions, ...approved.executions, ...replay.executions]).toEqual([read, reserve]);
    expect([...pending.executions, ...denied.executions]).toEqual([read]);
    return [pending, approved, denied, replay].map(({ prompt, text, finish, executions, ui }) => {
      const projectedUI = comparableUI(ui);
      projectedUI.id = "assistant";
      toolPart(projectedUI, reserveCall.toolName).approval!.id = "observed-approval";
      return { prompt, text, finish, executions, ui: projectedUI };
    });
  }
  const pinned = await exercise(runVercel);
  expect(await exercise(runGo)).toEqual(pinned);
});
