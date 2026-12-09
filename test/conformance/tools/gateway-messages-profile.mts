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

export function checkMessagesStreamEnd(events: readonly { type: string }[]) {
  assert.equal(events[0]?.type, "message_start", "missing Messages start event");
  assert.equal(events.filter(event => event.type === "message_start").length, 1, "expected one Messages start event");
  assert.equal(events.at(-1)?.type, "message_stop", "missing final Messages stop event");
  assert.equal(events.filter(event => event.type === "message_stop").length, 1, "expected one Messages stop event");
  assert.equal(events.at(-2)?.type, "message_delta", "missing Messages terminal delta");
}