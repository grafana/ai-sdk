import assert from "node:assert/strict";
import { readdirSync, lstatSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import Ajv from "ajv";
import { parseConfig, parseRequestSnapshots, type Config, type RequestSnapshot, type TestCase } from "./common.mts";
import { chatExchangeCount, chatRequestForRecording, continueChatRequest, type ChatCapture } from "./gateway-chat-client.mts";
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
  capture: ChatCapture | ChatCapture[];
  nativeRequest: RequestSnapshot | RequestSnapshot[];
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
  const count = chatExchangeCount(config);
  const multi = count > 1;
  assert.deepEqual(files, unary ? ["input.response.json"] : multi ? Array.from({ length: count }, (_, index) => `input-${index + 1}.chunks.txt`) : ["input.chunks.txt"],
    `recorded inputs do not match the configured operation for ${tc.name}`);
  const request = chatRequestForRecording(config);
  assert.equal(model, config.model, "acquisition model differs from the config");
  const requests = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  assert.equal(requests.length, files.length, "acquired native request count does not match inputs");
  checkChatExchanges(config, observedSDK);
  const bodies: Record<string, unknown>[] = [request];
  for (let i = 1; i < count; i++) bodies.push(continueChatRequest(config, bodies[i - 1], (observedSDK as ChatCapture[])[i - 1], i + 1 === count));
  for (let i = 0; i < bodies.length; i++) {
    assert.deepEqual(requests[i], {
      method: "POST", path: "/v1/chat/completions", headers: { authorization: "<redacted>", "content-type": "application/json" }, body: bodies[i],
    }, `acquired native request differs from the declared Chat exchange ${i + 1}`);
  }
  const fixture = { unary, responses: files.map(file => unary ? bytes[file] : fixtureResponse(bytes[file], tc.provider, join(tc.dir, file))) };
  return { tc, config, model, inputs, observedSDK, request, nativeRequest: multi ? requests : requests[0], fixture,
    supportsStructuredOutputs: config.responseFormat !== undefined };
}

export function checkBackendBearer(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers.authorization === `Bearer ${key}`, "native request did not use the backend bearer credential");
}

export function checkChatCapture(value: unknown, tool = false): asserts value is ChatCapture {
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
  assert.ok(choice?.index === 0 && typeof choice.text === "string" && Array.isArray(choice.tools) &&
    (tool ? choice.tools.length > 0 && choice.tools.length <= 3 : choice.text.trim() && !choice.tools.length), "unexpected Chat choice content");
  const [terminal] = capture.finishes;
  assert.ok(terminal?.index === choice.index && (tool ? terminal.reason === "tool_calls" : terminal.reason === "stop" || terminal.reason === "length"),
    "unexpected Chat terminal reason");
  const { prompt, completion, total } = capture.usage[0];
  assert.ok([prompt, completion, total].every(n => Number.isSafeInteger(n) && n >= 0) && total === prompt + completion, "invalid Chat usage");
}

export function checkChatExchanges(config: Config, value: unknown): asserts value is ChatCapture | ChatCapture[] {
  const count = chatExchangeCount(config);
  if (count > 1) {
    assert.ok(Array.isArray(value) && value.length === count, "Chat SDK observations do not match the declared exchange count");
    for (let i = 0; i < count; i++) checkChatCapture(value[i], i + 1 < count);
    return;
  }
  checkChatCapture(value);
  if (config.responseFormat) {
    assert.equal(value.finishes[0].reason, "stop", "structured output did not finish successfully");
    const parsed: unknown = JSON.parse(value.choices[0].text);
    assert.ok(new Ajv().compile(config.responseFormat.schema)(parsed), "captured Chat response violates its JSON schema");
  }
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
