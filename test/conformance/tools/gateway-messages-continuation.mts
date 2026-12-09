import assert from "node:assert/strict";
import Ajv from "ajv";
import { z } from "zod";
import type { Config } from "./common.mts";
import { checkMessagesToolResultDeclaration, messagesExchangeCount } from "./gateway-messages-client.mts";

const message = z.object({
  role: z.literal("assistant"), stopReason: z.literal("tool_use"),
  content: z.array(z.discriminatedUnion("type", [
    z.object({ type: z.literal("text"), text: z.string() }),
    z.object({ type: z.literal("tool_use"), id: z.string().min(1), name: z.string().min(1), input: z.record(z.string(), z.unknown()) }),
  ])),
});

export function createMessagesContinuation(config: Config) {
  const tools = config.tools ?? {};
  const ajv = new Ajv();
  const validators = new Map(Object.entries(tools).map(([name, tool]) => [name, ajv.compile(tool.inputSchema)]));
  const callsUsed = new Map<string, number>();
  const callIDs = new Set<string>();
  return (request: Record<string, unknown>, capture: unknown, final: boolean) => {
    const observed = z.object({ completed: z.literal(true), message }).parse(capture);
    const { content } = observed.message;
    const results = content.flatMap(block => {
      if (block.type !== "tool_use") return [];
      const validate = validators.get(block.name);
      assert.ok(validate?.(block.input), "Messages client tool call did not match its declared schema");
      assert.ok(!callIDs.has(block.id), "Messages SDK observed a duplicate tool call ID");
      callIDs.add(block.id);
      const tool = tools[block.name];
      checkMessagesToolResultDeclaration(tool);
      const used = callsUsed.get(block.name) ?? 0;
      callsUsed.set(block.name, used + 1);
      const isError = used === 0 && tool.mockError !== undefined;
      const value = isError ? tool.mockError : tool.mockResults?.[used - (tool.mockError === undefined ? 0 : 1)];
      assert.ok(value !== undefined, "Messages call had no matching fixture-owned result");
      const text = typeof value === "string" ? value : JSON.stringify(value);
      return [{ type: "tool_result", tool_use_id: block.id, content: [{ type: "text", text }], ...(isError ? { is_error: true } : {}) }];
    });
    assert.ok(results.length > 0 && results.length <= 4, "Messages tool turn must contain one to four observed tool calls");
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
