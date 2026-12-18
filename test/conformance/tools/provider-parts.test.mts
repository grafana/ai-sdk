import assert from "node:assert/strict";
import { test } from "node:test";
import { normalizeProviderPart } from "./provider-parts.mts";

test("retains native error fields without inferring status at the provider boundary", () => {
  for (const code of [429, "429"]) {
    const error = { message: "busy", type: "rated", code };
    assert.deepEqual(normalizeProviderPart({ type: "error", error: { ...error, data: "native evidence" } }, "openai-compatible"), {
      type: "error",
      error,
    });
  }
  const error = { message: "busy", code: "quota", statusCode: 429, isRetryable: false };
  assert.deepEqual(normalizeProviderPart({ type: "error", error }, "openai"), { type: "error", error });
});

test("does not project local parser error details", () => {
  const error = Object.assign(new Error("private parser text"), { code: "local" });
  assert.deepEqual(normalizeProviderPart({ type: "error", error }, "anthropic"), { type: "error" });
});
