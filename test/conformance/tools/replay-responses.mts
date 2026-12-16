import assert from "node:assert/strict";
import { resolve } from "node:path";
import { parseArgs } from "node:util";
import { officialClientPin } from "./official-profile.mts";
import { isCompletedResponsesSelector, loadCompletedResponsesCase, replayCompletedResponsesCase } from "./responses-completed-case.mts";
import { loadResponsesCase, replayResponsesCase, responsesSelector } from "./responses-output-limit-case.mts";

try {
  const { values } = parseArgs({ options: { scenario: { type: "string", multiple: true } } });
  const selector = values.scenario?.length === 1 ? values.scenario[0] : null;
  assert.ok(selector === responsesSelector || isCompletedResponsesSelector(selector), "Responses replay requires one recognized exact --scenario");
  const root = resolve(import.meta.dirname, "..");
  const version = officialClientPin("openai");
  if (isCompletedResponsesSelector(selector)) {
    const recording = loadCompletedResponsesCase(root, selector, version);
    const captures = await replayCompletedResponsesCase(recording);
    console.log(JSON.stringify({ case: selector, lane: "direct", sdk: version, inputs: recording.inputs,
      turns: captures.map(({ response, events, snapshots }) => ({ status: response.status, events: events.length,
        items: response.output.length, snapshots: snapshots.length, usage: response.usage })) }, null, 2));
  } else {
    const recording = loadResponsesCase(root, version);
    const { response, events, snapshots } = await replayResponsesCase(recording);
    console.log(JSON.stringify({ case: selector, lane: "direct", sdk: version,
      status: response.status, reason: response.incomplete_details.reason, events: events.length,
      items: response.output.length, textSnapshots: snapshots.length, usage: response.usage, inputs: recording.inputs }, null, 2));
  }
} catch (error) {
  console.error(`direct Responses replay failed: ${error instanceof Error ? error.message : "unknown error"}`);
  process.exitCode = 1;
}
