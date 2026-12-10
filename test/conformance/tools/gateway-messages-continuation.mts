import assert from "node:assert/strict";
import Ajv from "ajv";
import { z } from "zod";
import type { Config } from "./common.mts";
import { checkMessagesToolResultDeclaration, messagesExchangeCount } from "./gateway-messages-client.mts";
import { checkMessagesStreamEnd, checkMessagesToolInputs, messagesEvent, messagesScenarioProfile } from "./gateway-messages-profile.mts";

const message = z.object({
  role: z.literal("assistant"), stopReason: z.literal("tool_use"),
  content: z.array(z.discriminatedUnion("type", [
    z.object({ type: z.literal("text"), text: z.string() }),
    z.object({ type: z.literal("tool_use"), id: z.string().min(1), name: z.string().min(1), input: z.record(z.string(), z.unknown()) }),
  ])),
});

export function createMessagesContinuation(config: Config) {
  const tools = config.tools ?? {};
  const { toolTurns } = messagesScenarioProfile(config);
  const ajv = new Ajv();
  const validators = new Map(Object.entries(tools).map(([name, tool]) => {
    const validate = ajv.compile(tool.inputSchema);
    assert.ok(!("$async" in validate) || validate.$async !== true, "Messages tool schema must validate synchronously");
    return [name, validate];
  }));
  const callsUsed = new Map<string, number>();
  const callIDs = new Set<string>();
  let turnIndex = 0;
  let previousResults: { name: string; value: unknown; isError: boolean }[] = [];
  return (request: Record<string, unknown>, capture: unknown, final: boolean) => {
    const observed = z.object({ completed: z.literal(true), message, events: z.array(messagesEvent) }).parse(capture);
    checkMessagesStreamEnd(observed.events);
    const { content } = observed.message;
    checkMessagesToolInputs(content, observed.events);
    const calls = content.filter(block => block.type === "tool_use");
    assert.ok(calls.length > 0 && calls.length <= 4, "Messages tool turn must contain one to four observed tool calls");
    const turn = toolTurns?.[turnIndex++];
    if (turn) assert.deepEqual(calls.map(call => call.name).sort(), [...turn.calls].sort(), "Messages SDK tool turn did not observe the declared calls");
    if (turn?.readsPrevious) {
      const { tool, field, argument } = turn.readsPrevious;
      const prior = previousResults.find(result => result.name === tool && !result.isError);
      const record = z.record(z.string(), z.unknown()).safeParse(prior?.value);
      assert.ok(record.success && Object.hasOwn(record.data, field) && Object.hasOwn(calls[0].input, argument),
        "dependent Messages tool call needs a field from the preceding successful result");
      assert.deepEqual(calls[0].input[argument], record.data[field], "dependent Messages tool argument differs from the preceding result");
    }
    previousResults = [];
    const results = calls.map(block => {
      const validate = validators.get(block.name);
      assert.equal(validate?.(block.input), true, "Messages client tool call did not match its declared schema");
      assert.ok(!callIDs.has(block.id), "Messages SDK observed a duplicate tool call ID");
      callIDs.add(block.id);
      const tool = tools[block.name];
      checkMessagesToolResultDeclaration(tool);
      const used = callsUsed.get(block.name) ?? 0;
      callsUsed.set(block.name, used + 1);
      const isError = used === 0 && tool.mockError !== undefined;
      const value = isError ? tool.mockError : tool.mockResults?.[used - (tool.mockError === undefined ? 0 : 1)];
      assert.ok(value !== undefined, "Messages call had no matching fixture-owned result");
      previousResults.push({ name: block.name, value, isError });
      const text = typeof value === "string" ? value : JSON.stringify(value);
      return { type: "tool_result", tool_use_id: block.id, content: [{ type: "text", text }], ...(isError ? { is_error: true } : {}) };
    });
    if (turn?.resultOrder === "reverse") results.reverse();
    assert.ok(Array.isArray(request.messages), "continuation needs the previous Messages history");
    const next = { ...request, tool_choice: { type: final ? "none" : "any" }, messages: [
      ...request.messages, { role: "assistant", content }, { role: "user", content: results },
    ] };
    assert.ok(Buffer.byteLength(JSON.stringify(next), "utf8") <= 16_384, "Messages continuation exceeds the public payload limit");
    return next;
  };
}

export async function runMessagesExchanges(config: Config, request: Record<string, unknown>, invoke: (request: Record<string, unknown>) => Promise<unknown>) {
  const count = messagesExchangeCount(config);
  const captures: unknown[] = [];
  const next = createMessagesContinuation(config);
  for (let index = 0; index < count; index++) {
    const capture = await invoke(request);
    captures.push(capture);
    const status = z.object({ completed: z.boolean() }).parse(capture);
    if (!status.completed || index + 1 === count) break;
    request = next(request, capture, index + 2 === count);
  }
  return count === 1 ? captures[0] : captures;
}
