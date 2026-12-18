import { createAnthropic } from "@ai-sdk/anthropic";
import { safeValidateTypes } from "@ai-sdk/provider-utils";
import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

describe("Anthropic computer toolset", () => {
  it("assembles an application tool call with normalized input and toolset metadata", async () => {
    const { chunks, snapshots } = await readToolStateStream(await fetchScenario("anthropic-computer-toolset"));
    const input = { action: "screenshot" };
    const meta = { anthropic: { toolsetName: "computer" } };

    expect(chunks.find(chunk => chunk.type === "tool-input-start")).toMatchObject({
      toolName: "desktop", toolCallId: "member",
    });
    const deltas = chunks.flatMap(chunk =>
      chunk.type === "tool-input-delta" && chunk.toolCallId === "member" ? [chunk.inputTextDelta] : []);
    expect(deltas).toHaveLength(1);
    expect(JSON.parse(deltas[0])).toEqual(input);
    expect(chunks.find(chunk => chunk.type === "tool-input-available")).toMatchObject({
      toolName: "desktop", toolCallId: "member", input, providerMetadata: meta,
    });
    expect(snapshots.at(-1)?.parts).toContainEqual(expect.objectContaining({
      type: "tool-desktop", toolCallId: "member", state: "input-available", input, callProviderMetadata: meta,
    }));

    const { inputSchema } = createAnthropic({ apiKey: "test-key" }).tools.computerToolset_20260801({
      configs: { zoom: { enabled: false } },
    });
    expect((await safeValidateTypes({ value: input, schema: inputSchema })).success).toBe(true);
    expect((await safeValidateTypes({ value: { action: "zoom" }, schema: inputSchema })).success).toBe(false);
  });
});
