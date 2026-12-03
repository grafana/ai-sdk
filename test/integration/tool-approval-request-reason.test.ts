import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { convertToModelMessages, readUIMessageStream, simulateReadableStream, uiMessageChunkSchema, type UIMessage, type UIMessageChunk } from "ai";
import { expect, it } from "vitest";
import { fetchScenario } from "./helpers.js";

it.each(["over budget", "", " "])("preserves approval request reason %j through SSE and history", async reason => {
  const response = await fetchScenario("tool-approval-request-reason", {
    headers: { "content-type": "application/json" }, body: JSON.stringify({ reason }),
  });
  expect(response.status).toBe(200);
  const chunks: UIMessageChunk[] = [];
  for await (const parsed of parseJsonEventStream({ stream: response.body!, schema: uiMessageChunkSchema })) {
    expect(parsed.success).toBe(true);
    if (parsed.success) chunks.push(parsed.value);
  }
  const requestReason = reason === "" ? {} : { reason };
  expect(chunks.filter(chunk => chunk.type === "tool-approval-request")).toEqual([
    { type: "tool-approval-request", approvalId: "approval-1", toolCallId: "call-1", ...requestReason },
  ]);
  let message: UIMessage | undefined;
  for await (const next of readUIMessageStream({ stream: simulateReadableStream({ chunks }), terminateOnError: true })) message = next;
  expect(message).toBeDefined();
  const part = message!.parts.find(part => part.type === "tool-transfer");
  expect(part).toMatchObject({ state: "approval-requested", approval: { id: "approval-1" } });
  if (reason === "") expect(part).not.toHaveProperty("approval.requestReason");
  else expect(part).toHaveProperty("approval.requestReason", reason);

  const modelMessages = await convertToModelMessages([message!]);
  const expectedRequest = { type: "tool-approval-request", approvalId: "approval-1", toolCallId: "call-1", ...requestReason };
  expect(modelMessages).toEqual([{ role: "assistant", content: [
    { type: "tool-call", toolCallId: "call-1", toolName: "transfer", input: {} }, expectedRequest,
  ] }]);

  for (const body of [{ chunks }, { messages: [message!] }]) {
    const persisted = await fetchScenario("ui-tool-state-persistence", {
      headers: { "content-type": "application/json" }, body: JSON.stringify(body),
    });
    expect(persisted.status).toBe(200);
    const go = await persisted.json();
    expect(go.modelMessages).toEqual(JSON.parse(JSON.stringify(modelMessages)));
    expect(go.uiMessages[0].parts.find((part: { type: string }) => part.type === "tool-transfer").approval).toEqual({
      id: "approval-1", ...(reason === "" ? {} : { requestReason: reason }),
    });
  }
});
