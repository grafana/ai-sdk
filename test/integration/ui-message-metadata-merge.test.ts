import { describe, expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

describe("UI message metadata merging", () => {
  it("matches pinned reader write points for nested objects, arrays and null", async () => {
    const body = JSON.stringify({
      chunks: [
        {
          type: "start",
          messageId: "msg-1",
          messageMetadata: {
            nested: { keep: true, arr: [1, 2], clear: "before" },
          },
        },
        {
          type: "message-metadata",
          messageMetadata: {
            nested: { arr: [3], clear: null },
            newBranch: { added: true },
          },
        },
        { type: "finish", messageMetadata: { nested: { done: true } } },
      ],
    });
    const wire = await fetchScenario("ui-tool-state-chunks", { body });
    const ts = await readToolStateStream(wire);
    expect(ts.chunks).toEqual(JSON.parse(body).chunks);

    const persisted = await fetchScenario("ui-tool-state-persistence", { body });
    expect(persisted.status).toBe(200);
    const go = await persisted.json();
    expect(ts.snapshots).toHaveLength(3);
    expect(go.snapshots.map((message: { metadata: unknown }) => message.metadata))
      .toEqual(ts.snapshots.map(message => message.metadata));
    expect(go.uiMessages[0].metadata).toEqual({
      nested: { keep: true, arr: [3], clear: null, done: true },
      newBranch: { added: true },
    });
  });

  it.each([
    { name: "omitted", update: {}, goMetadata: { keep: true }, goSnapshots: 1, tsMetadata: { keep: true }, tsSnapshots: 1 },
    { name: "null", update: { messageMetadata: null }, goMetadata: null, goSnapshots: 2, tsMetadata: { keep: true }, tsSnapshots: 1 },
    { name: "array", update: { messageMetadata: [2] }, goMetadata: [2], goSnapshots: 2, tsMetadata: { keep: true, 0: 2 }, tsSnapshots: 2 },
  ])("retains Go top-level metadata behavior for $name updates", async ({ update, goMetadata, goSnapshots, tsMetadata, tsSnapshots }) => {
    const chunks = [
      { type: "start", messageId: "msg-1", messageMetadata: { keep: true } },
      { type: "finish", ...update },
    ];
    const body = JSON.stringify({ chunks });
    const ts = await readToolStateStream(await fetchScenario("ui-tool-state-chunks", { body }));
    expect(ts.chunks).toEqual(chunks);
    expect(ts.snapshots).toHaveLength(tsSnapshots);
    expect(ts.snapshots.at(-1)?.metadata).toEqual(tsMetadata);

    const persisted = await fetchScenario("ui-tool-state-persistence", { body });
    expect(persisted.status).toBe(200);
    const go = await persisted.json();
    expect(go.snapshots).toHaveLength(goSnapshots);
    expect(go.snapshots.at(-1).metadata).toEqual(goMetadata);
    expect(go.uiMessages[0].metadata).toEqual(goMetadata);
  });

  it("retains the exact Go number token in both snapshots and the final message", async () => {
    const response = await fetchScenario("ui-tool-state-persistence", {
      body: `{"chunks":[
        {"type":"start","messageId":"msg-1","messageMetadata":{"counter":9007199254740993}},
        {"type":"message-metadata","messageMetadata":{"done":true}}
      ]}`,
    });
    expect(response.status).toBe(200);
    const encoded = await response.text();
    expect(encoded.match(/"counter":9007199254740993(?=[,}])/g)).toHaveLength(3);
    expect(JSON.parse(encoded).uiMessages[0].metadata.done).toBe(true);
  });
});
