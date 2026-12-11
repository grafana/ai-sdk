import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

describe("Anthropic implicit code execution from March web tools", () => {
  it.each([false, true])("retains dynamic provider output with JSON fallback=%s", async fallback => {
    const { chunks, snapshots } = await readToolStateStream(await fetchScenario(`anthropic-dynamic-web?fallback=${fallback}`));
    for (const type of ["tool-input-start", "tool-input-available"]) {
      expect(chunks.find(chunk => chunk.type === type && "toolCallId" in chunk && chunk.toolCallId === "code-1")).toMatchObject({
        providerExecuted: true, dynamic: true,
      });
    }
    const input = { type: "programmatic-tool-call", code: 'print("snowman ☃")\n' };
    const deltas = chunks.flatMap(chunk =>
      chunk.type === "tool-input-delta" && chunk.toolCallId === "code-1" ? [chunk.inputTextDelta] : []);
    expect(deltas).toEqual([' {\n"code"', ' : "print(\\\"snowman ☃\\\")\\n"} ']);
    expect(JSON.parse(deltas.join(""))).toEqual({ code: input.code });
    expect(chunks.find(chunk => chunk.type === "tool-input-available" && chunk.toolCallId === "code-1"))
      .toMatchObject({ input });
    expect(snapshots.at(-1)?.parts.find(part => part.type === "dynamic-tool")).toMatchObject({
      toolName: "code_execution", toolCallId: "code-1", state: "output-available", providerExecuted: true, input,
    });
  });
});
