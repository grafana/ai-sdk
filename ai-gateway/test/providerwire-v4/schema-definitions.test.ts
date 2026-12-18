import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";
import { compileDefinition, formatValidationErrors } from "./schema.ts";

const specimens: Record<string, Record<string, unknown>> = {
  fileDataData: { type: "data", data: "" },
  fileDataUrl: { type: "url", url: "https://example.com/%" },
  fileDataReference: { type: "reference", reference: { provider: "file" } },
  fileDataText: { type: "text", text: "" },
  textPart: { type: "text", text: "" },
  reasoningPart: { type: "reasoning", text: "" },
  customPart: { type: "custom", kind: "provider.kind" },
  filePart: { type: "file", data: { type: "data", data: "" }, mediaType: "text/plain" },
  reasoningFilePart: {
    type: "reasoning-file",
    data: { type: "data", data: "" },
    mediaType: "text/plain",
  },
  toolCallPart: { type: "tool-call", toolCallId: "call", toolName: "tool", input: null },
  toolResultPart: {
    type: "tool-result",
    toolCallId: "call",
    toolName: "tool",
    output: { type: "execution-denied" },
  },
  toolApprovalResponsePart: { type: "tool-approval-response", approvalId: "approval", approved: false },
  toolResultTextOutput: { type: "text", value: "" },
  toolResultJsonOutput: { type: "json", value: null },
  toolResultDeniedOutput: { type: "execution-denied" },
  toolResultErrorTextOutput: { type: "error-text", value: "" },
  toolResultErrorJsonOutput: { type: "error-json", value: null },
  toolResultContentOutput: { type: "content", value: [] },
  toolResultContentCustom: { type: "custom" },
  systemMessage: { role: "system", content: "" },
  userMessage: { role: "user", content: [] },
  assistantMessage: { role: "assistant", content: [] },
  toolMessage: { role: "tool", content: [] },
  functionTool: { type: "function", name: "tool", inputSchema: {} },
  providerTool: { type: "provider", id: "provider.tool", name: "tool", args: {} },
  inputExample: { input: {} },
  toolChoiceAuto: { type: "auto" },
  toolChoiceNone: { type: "none" },
  toolChoiceRequired: { type: "required" },
  toolChoiceNamed: { type: "tool", toolName: "tool" },
  responseFormatText: { type: "text" },
  responseFormatJson: { type: "json" },
};

describe("finite request object definitions", () => {
  it("has a specimen for every object definition with required members", () => {
    const schema = JSON.parse(
      readFileSync(new URL("../../providerwire/v4/schema/request.json", import.meta.url), "utf8"),
    ) as { $defs: Record<string, { type?: string; required?: string[] }> };
    const requiredObjects = Object.entries(schema.$defs)
      .filter(([, definition]) => definition.type === "object" && definition.required?.length)
      .map(([name]) => name)
      .sort();

    assert.deepEqual(Object.keys(specimens).sort(), requiredObjects);
  });

  for (const [name, specimen] of Object.entries(specimens)) {
    it(`enforces ${name} required members`, () => {
      const validate = compileDefinition(name);
      assert.equal(validate(specimen), true, formatValidationErrors(validate.errors));

      for (const property of Object.keys(specimen)) {
        const missing = { ...specimen };
        delete missing[property];
        assert.equal(validate(missing), false, `${name} accepted missing ${property}`);
      }
    });
  }
});
