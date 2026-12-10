import assert from "node:assert/strict";
import { resolve } from "node:path";
import { parseArgs } from "node:util";
import { officialClientPin } from "./official-profile.mts";
import { loadResponsesCase, replayResponsesCase, responsesSelector } from "./responses-output-limit-case.mts";

try {
  const { values } = parseArgs({ options: { scenario: { type: "string", multiple: true } } });
  assert.ok(values.scenario?.length === 1 && values.scenario[0] === responsesSelector,
    `Responses replay requires one exact --scenario ${responsesSelector}`);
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
