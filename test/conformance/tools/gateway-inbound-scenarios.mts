import assert from "node:assert/strict";
import { readdirSync, lstatSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import { parseConfig, parseRequestSnapshots, type Config, type RequestSnapshot, type TestCase } from "./common.mts";
import { chatExchangeCount, chatRequestForRecording, checkChatCapture, checkChatSchema, continueChatRequest, type ChatCapture } from "./gateway-chat-client.mts";
export { checkChatCapture } from "./gateway-chat-client.mts";
import { acquisitionRequestFile, officialStreamValues, officialUnaryValue, openAIChat, readAcquisition } from "./official-profile.mts";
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
  const suffix = files[0].endsWith(".sse") ? "sse" : "chunks.txt";
  assert.deepEqual(files, unary ? ["input.response.json"] : Array.from({ length: count }, (_, index) => `input${multi ? `-${index + 1}` : ""}.${suffix}`),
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
  const fixture = { unary, responses: files.map(file => {
    if (unary) {
      officialUnaryValue(bytes[file]);
      return bytes[file];
    }
    if (file.endsWith(".sse")) officialStreamValues(bytes[file], openAIChat.terminal);
    return fixtureResponse(bytes[file], tc.provider, join(tc.dir, file));
  }) };
  return { tc, config, model, inputs, observedSDK, request, nativeRequest: multi ? requests : requests[0], fixture,
    supportsStructuredOutputs: config.responseFormat !== undefined };
}

export function checkBackendBearer(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers.authorization === `Bearer ${key}`, "native request did not use the backend bearer credential");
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
    checkChatSchema(config.responseFormat.schema, parsed, "captured Chat response violates its JSON schema");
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
