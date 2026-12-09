import assert from "node:assert/strict";
import { readdirSync, lstatSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot, type TestCase } from "./common.mts";
import { chatRequestForRecording, type ChatCapture } from "./gateway-chat-client.mts";
import { acquisitionRequestFile, readAcquisition } from "./official-profile.mts";
import { fixtureResponse, replayInputFiles } from "./replay.mts";

const backend = "openai-compatible";
export const chatAPI = "openai-chat-completions";
export const chatDrivers = ["openai-go", "openai-node"] as const;
export const chatExpectedFile = "expected-inbound-chat.json";
export const chatAlias = "chat";

export interface ChatExpectation {
  reference: { client: "openai-node"; version: string };
  inputs: Record<string, string>;
  capture: ChatCapture;
  nativeRequest: RequestSnapshot;
}

export function discoverChatCases(root: string): TestCase[] {
  const recorded = join(root, backend, "recorded");
  const cases = readdirSync(recorded, { withFileTypes: true })
    .filter(entry => entry.isDirectory() || entry.isSymbolicLink())
    .map(entry => {
      if (!entry.isDirectory()) throw new Error(`recorded case must be a directory: ${entry.name}`);
      return { name: `${backend}/recorded/${entry.name}`, dir: join(recorded, entry.name), provider: backend };
    });
  assert.ok(cases.length, "no recorded Chat cases");
  return cases.sort((a, b) => a.name.localeCompare(b.name));
}

export function loadChatCase(tc: TestCase, version: string) {
  assert.ok(lstatSync(tc.dir).isDirectory(), "not a regular recorded Chat case directory");
  assert.equal(tc.provider, backend);
  const files = replayInputFiles(tc.dir);
  const acquisition = readAcquisition(tc.dir, version, files);
  const { bytes, inputs, observedSDK, model } = acquisition;
  const config = parseConfig(bytes["config.yaml"].toString("utf8"), join(tc.dir, "config.yaml"));
  const unary = config.operation === "generate";
  const input = unary ? "input.response.json" : "input.chunks.txt";
  assert.deepEqual(files, [input], `expected one recorded ${unary ? "unary" : "streaming"} input for ${tc.name}`);
  const request = chatRequestForRecording(config);
  assert.equal(model, config.model, "acquisition model differs from the config");
  const requests = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  assert.equal(requests.length, 1, "expected one acquired native request");
  const [nativeRequest] = requests;
  assert.deepEqual(nativeRequest, {
    method: "POST", path: "/v1/chat/completions", headers: { authorization: "<redacted>", "content-type": "application/json" }, body: request,
  }, "acquired native request differs from the declared Chat request");
  const fixture = { unary, responses: [unary ? bytes[input] : fixtureResponse(bytes[input], tc.provider, join(tc.dir, input))] };
  checkChatCapture(observedSDK);
  return { tc, model, inputs, observedSDK, request, nativeRequest, fixture, supportsStructuredOutputs: config.responseFormat !== undefined };
}

export function checkBackendBearer(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers.authorization === `Bearer ${key}`, "native request did not use the backend bearer credential");
}

export function checkChatCapture(value: unknown): asserts value is ChatCapture {
  assert.ok(value && typeof value === "object", "invalid Chat SDK driver capture");
  const capture = value as ChatCapture;
  assert.equal(capture.error, undefined, "Chat SDK stream error");
  assert.equal(capture.completed, true, "Chat SDK did not complete");
  assert.ok(typeof capture.id === "string" && capture.id && typeof capture.model === "string" && capture.model &&
    Number.isSafeInteger(capture.created) && capture.created > 0, "missing native response identity");
  assert.ok(Array.isArray(capture.choices) && capture.choices.length === 1, "expected one assembled Chat choice");
  assert.ok(Array.isArray(capture.finishes) && capture.finishes.length === 1, "expected one Chat terminal choice");
  assert.ok(Array.isArray(capture.usage) && capture.usage.length === 1, "expected one Chat usage result");
  const [choice] = capture.choices;
  assert.ok(choice?.index === 0 && typeof choice.text === "string" && choice.text.trim() && Array.isArray(choice.tools) && !choice.tools.length,
    "expected one nonempty text choice with no tool calls");
  const [terminal] = capture.finishes;
  assert.ok(terminal?.index === choice.index && (terminal.reason === "stop" || terminal.reason === "length"), "expected a recorded Chat text terminal reason");
  const { prompt, completion, total } = capture.usage[0];
  assert.ok([prompt, completion, total].every(n => Number.isSafeInteger(n) && n >= 0) && total === prompt + completion, "invalid Chat usage");
}

export function loadChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string): ChatExpectation {
  const path = join(recording.tc.dir, chatExpectedFile);
  assert.ok(lstatSync(path).isFile(), "not a regular Chat expectation file");
  const expected = JSON.parse(readFileSync(path, "utf8")) as ChatExpectation;
  assert.deepEqual(expected.reference, { client: "openai-node", version }, "stale Chat reference SDK; regenerate the direct expectation");
  assert.deepEqual(expected.inputs, recording.inputs, "stale Chat acquisition digest; regenerate the direct expectation");
  assert.deepEqual(expected.nativeRequest, recording.nativeRequest, "direct Chat request differs from the acquired request");
  assert.deepEqual(expected.capture, recording.observedSDK, "direct Chat capture differs from the acquired SDK result");
  return expected;
}
