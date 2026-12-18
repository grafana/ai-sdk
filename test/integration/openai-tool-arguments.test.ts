import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

it("reads escaped OpenAI arguments and keeps completed calls authoritative", async () => {
  const { chunks, snapshots } = await readToolStateStream(await fetchScenario("openai-tool-arguments"));
  const code = { containerId: 'ctr"\\☃', code: 'print("☃")\n' };
  const patch = {
    callId: 'call"\\',
    operation: { type: "update_file", path: 'src/"x\\y".txt', diff: 'final "\\\n' },
  };
  for (const [id, name, input, preview] of [
    ["ci_1", "python", code, code],
    [patch.callId, "patch", patch, { ...patch, operation: { ...patch.operation, diff: 'preview "\\\n' } }],
  ] as const) {
    const deltas = chunks.flatMap(chunk =>
      chunk.type === "tool-input-delta" && chunk.toolCallId === id ? [chunk.inputTextDelta] : []);
    expect(JSON.parse(deltas.join(""))).toEqual(preview);
    expect(chunks.find(chunk => chunk.type === "tool-input-available" && chunk.toolCallId === id))
      .toMatchObject({ input, toolName: name });
    expect(snapshots.at(-1)?.parts.find(part => "toolCallId" in part && part.toolCallId === id))
      .toMatchObject({ input, toolCallId: id });
  }
});
