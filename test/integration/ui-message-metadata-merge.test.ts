import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";
import { readToolStateStream } from "./ui-tool-state-helpers.js";

it("merges message metadata like the pinned TypeScript reader", async () => {
  const chunks = [
    {
      type: "start",
      messageId: "msg-1",
      messageMetadata: { nested: { keep: true, items: [1, 2], clear: "before" } },
    },
    {
      type: "message-metadata",
      messageMetadata: { nested: { items: [3], clear: null }, ready: true },
    },
  ];
  const body = JSON.stringify({ chunks });
  const ts = await readToolStateStream(await fetchScenario("ui-tool-state-chunks", { body }));
  expect(ts.chunks).toEqual(chunks);

  const response = await fetchScenario("ui-tool-state-persistence", { body });
  expect(response.status).toBe(200);
  const go = await response.json();
  expect(ts.snapshots).toHaveLength(2);
  expect(go.snapshots.map((message: { metadata: unknown }) => message.metadata))
    .toEqual(ts.snapshots.map(message => message.metadata));
  expect(go.uiMessages[0].metadata).toEqual({
    nested: { keep: true, items: [3], clear: null },
    ready: true,
  });
});
