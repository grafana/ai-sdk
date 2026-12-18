import assert from "node:assert/strict";
import { z } from "zod";
import type { Config } from "./common.mts";

const toolName = z.string().regex(/^[A-Za-z0-9_-]{1,64}$/);
const toolTurn = z.strictObject({
  calls: z.array(toolName).min(1).max(4),
  resultOrder: z.literal("reverse").optional(),
  readsPrevious: z.strictObject({ tool: toolName, field: z.string().min(1), argument: z.string().min(1) }).optional(),
});
const messages = z.strictObject({
  max_tokens: z.number().int().min(1).max(192).optional(),
  stop_sequences: z.array(z.string().min(1).max(64).refine(value => !value.includes("${"))).min(1).max(4).optional(),
  stopReason: z.enum(["end_turn", "max_tokens", "stop_sequence"]).optional(),
  toolTurns: z.array(toolTurn).min(1).max(3).optional(),
});

export function messagesScenarioProfile(config: Config): z.infer<typeof messages> {
  if (config.providerOptions === undefined) return {};
  const profile = z.strictObject({ "anthropic-messages": messages }).safeParse(config.providerOptions);
  assert.ok(profile.success, "unsupported Messages recording provider options");
  const options = profile.data["anthropic-messages"];
  if (options.stopReason === "stop_sequence") assert.ok(options.stop_sequences, "stop_sequence evidence requires declared stop sequences");
  if (options.toolTurns) {
    assert.equal(options.toolTurns.length, (config.stopWhenStepCount ?? 1) - 1, "Messages tool turns must describe every continuation");
    for (const [index, turn] of options.toolTurns.entries()) {
      for (const tool of turn.calls) assert.ok(Object.hasOwn(config.tools ?? {}, tool), "Messages turn declares an unknown tool");
      if (turn.resultOrder === "reverse") assert.ok(turn.calls.length > 1, "reversed Messages results require multiple declared calls");
      const dependency = turn.readsPrevious;
      if (dependency) {
        const previous: z.infer<typeof toolTurn> | undefined = options.toolTurns[index - 1];
        assert.ok(turn.calls.length === 1 && previous?.calls.filter(name => name === dependency.tool).length === 1,
          "dependent Messages turn requires one previous result from its named tool and one current call");
      }
    }
  }
  return options;
}

const toolStart = z.object({ id: z.string().min(1), name: z.string().min(1), input: z.record(z.string(), z.unknown()) });
export const messagesEvent = z.object({
  type: z.string().min(1), index: z.number().int().nonnegative().optional(), delta: z.string().optional(),
  toolStart: toolStart.optional(), inputJSONDelta: z.string().optional(),
});

export function checkMessagesToolInputs(content: readonly { type: string }[], events: readonly z.infer<typeof messagesEvent>[]) {
  const tools = new Map<number, { start: z.infer<typeof toolStart>; fragments: string[]; closed: boolean }>();
  for (const event of events) {
    const index = event.index;
    if (event.toolStart) {
      assert.ok(event.type === "content_block_start" && index !== undefined && content[index]?.type === "tool_use" && !tools.has(index),
        "Messages tool start must address a new tool block");
      tools.set(index, { start: event.toolStart, fragments: [], closed: false });
    }
    const tool = index === undefined ? undefined : tools.get(index);
    if (event.inputJSONDelta !== undefined) {
      assert.ok(event.type === "content_block_delta" && tool && !tool.closed, "Messages input JSON delta needs an open tool block");
      tool.fragments.push(event.inputJSONDelta);
    }
    if (tool && event.type === "content_block_stop") {
      assert.ok(!tool.closed, "Messages tool block is already closed");
      tool.closed = true;
    }
  }
  for (const [index, block] of content.entries()) {
    if (block.type !== "tool_use") continue;
    const observed = toolStart.parse(block);
    const tool = tools.get(index);
    assert.ok(tool?.closed, "Messages tool call needs a complete observed block");
    assert.equal(observed.id, tool.start.id, "Messages tool call ID differs from its start event");
    assert.equal(observed.name, tool.start.name, "Messages tool name differs from its start event");
    const fragments = tool.fragments.join("");
    let input: unknown = tool.start.input;
    if (fragments) {
      assert.deepEqual(tool.start.input, {}, "Messages fragmented tool input needs an empty start object");
      try { input = JSON.parse(fragments); }
      catch { throw new Error("Messages tool input fragments do not form complete JSON"); }
    }
    assert.deepEqual(input, observed.input, "Messages tool input differs from its observed SDK projection");
  }
}

export function checkMessagesStreamEnd(events: readonly { type: string }[]) {
  assert.equal(events[0]?.type, "message_start", "missing Messages start event");
  assert.equal(events.filter(event => event.type === "message_start").length, 1, "expected one Messages start event");
  assert.equal(events.at(-1)?.type, "message_stop", "missing final Messages stop event");
  assert.equal(events.filter(event => event.type === "message_stop").length, 1, "expected one Messages stop event");
  assert.equal(events.at(-2)?.type, "message_delta", "missing Messages terminal delta");
}