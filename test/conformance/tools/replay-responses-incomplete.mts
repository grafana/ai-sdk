import assert from "node:assert/strict";
import { resolve } from "node:path";
import { officialClientPin, responsesSelector } from "./official-profile.mts";
import { loadResponsesCase, replayResponsesCase } from "./responses-incomplete.mts";

try {
  assert.equal(process.argv.length, 2, "Responses replay accepts no case or origin overrides");
  const root = resolve(import.meta.dirname, "..");
  const recording = loadResponsesCase(root, officialClientPin("openai"));
  const { response, events, snapshots } = await replayResponsesCase(recording);
  console.log(JSON.stringify({ case: responsesSelector, lane: "direct", sdk: recording.version,
    status: response.status, reason: response.incomplete_details.reason, events: events.length,
    items: response.output.length, textSnapshots: snapshots.length, usage: response.usage, inputs: recording.inputs }, null, 2));
} catch (error) {
  console.error(`direct Responses replay failed: ${error instanceof Error ? error.message : "unknown error"}`);
  process.exitCode = 1;
}
