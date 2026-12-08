import assert from "node:assert/strict";
import { z } from "zod";

const role = z.enum(["user", "assistant"]);
const history = z.object({ messages: z.array(z.looseObject({ role, content: z.unknown() })) });
const text = z.object({ type: z.literal("text"), text: z.string() });
const tool = z.object({
  type: z.literal("tool_use"), id: z.string().min(1), name: z.string().min(1), input: z.record(z.string(), z.unknown()),
});
const result = z.object({
  type: z.literal("tool_result"), tool_use_id: z.string().min(1), content: z.union([z.string(), z.array(text)]), is_error: z.boolean().optional(),
});
const blocks = z.array(z.discriminatedUnion("type", [text, tool]));
const sdkTurn = z.object({ completed: z.literal(true), message: z.object({ role: z.literal("assistant"), stopReason: z.literal("tool_use"), content: blocks }) });

export function continueMessagesRequest(request: Record<string, unknown>, capture: unknown, nextFixtureRequest: unknown) {
  const previous = history.parse(request).messages;
  const { message: { content: observed } } = sdkTurn.parse(capture);
  const fixture = history.parse(nextFixtureRequest).messages;
  const [assistant, user] = fixture.slice(-2);
  assert.ok(assistant?.role === "assistant" && user?.role === "user", "fixture continuation must end in assistant calls and user results");

  const expected = blocks.parse(assistant.content);
  assert.equal(observed.length, expected.length, "SDK produced the expected number of assistant blocks");
  const sdkIDs = new Map<string, string>();
  const observedIDs = new Set<string>();
  for (const [i, block] of observed.entries()) {
    const reference = expected[i];
    if (block.type === "text") {
      assert.deepEqual(block, reference, "SDK assistant text differs from the fixture continuation");
    } else {
      assert.equal(reference.type, "tool_use", "SDK tool order differs from the fixture continuation");
      assert.equal(block.name, reference.name, "SDK tool name differs from the fixture continuation");
      assert.deepEqual(block.input, reference.input, "SDK tool arguments differ from the fixture continuation");
      assert.ok(!sdkIDs.has(reference.id) && !observedIDs.has(block.id), "tool-call IDs must be unique within a turn");
      sdkIDs.set(reference.id, block.id);
      observedIDs.add(block.id);
    }
  }
  assert.ok(sdkIDs.size, "fixture continuation needs at least one SDK tool call");

  const results = z.array(result).parse(user.content).map(item => {
    const id = sdkIDs.get(item.tool_use_id);
    assert.ok(id, "fixture tool result must correspond to a distinct current assistant call");
    sdkIDs.delete(item.tool_use_id);
    return { ...item, tool_use_id: id };
  });
  assert.equal(sdkIDs.size, 0, "each SDK tool call needs a result from the fixture");
  return { ...request, messages: [...previous, { role: "assistant", content: observed }, { role: "user", content: results }] };
}
