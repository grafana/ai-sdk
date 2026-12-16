import assert from "node:assert/strict";
import { lstatSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { isDeepStrictEqual } from "node:util";
import type OpenAI from "openai";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot } from "./common.mts";
import { acquisitionFiles, acquisitionRequestFile, officialProfileRoot, officialStreamValues, openAIResponses, readAcquisition } from "./official-profile.mts";
import { replayRequestErrors, startReplayServer } from "./replay.mts";
import { captureIncompleteResponse, checkIncompleteResponse, nativeIncompleteResponse, verifyResponsesReferenceVersion } from "./responses-incomplete.mts";

export const responsesCase = "responses-max-output-tokens";
export const responsesSelector = `openai/recorded/${responsesCase}`;
export const responsesConfig = Object.freeze({
  model: "gpt-4.1-mini",
  prompt: "Write a numbered list of 100 different colors, one color per line. Do not summarize or stop early.",
  maxRetries: 0,
});
const outputBudget = 16;
const inputFile = "input.sse";
export const responsesClient = "openai-node";

export function responsesDirectory(root: string, selector = responsesSelector) {
  const inbound = officialProfileRoot(root);
  const dir = join(inbound, selector);
  const paths = [join(root, "testdata"), inbound, join(inbound, "openai"), join(inbound, "openai", "recorded"), dir];
  for (const path of paths) assert.ok(lstatSync(path).isDirectory(), "Responses acquisition path must use regular directories");
  return dir;
}

export function responsesRequest() {
  return {
    model: responsesConfig.model,
    input: [{ role: "user", content: [{ type: "input_text", text: responsesConfig.prompt }] }],
    stream: true,
    store: false,
    max_output_tokens: outputBudget,
  } satisfies OpenAI.Responses.ResponseCreateParamsStreaming;
}

export function checkResponsesNativeCase(values: readonly unknown[]) {
  const native = nativeIncompleteResponse(values);
  assert.ok(native.events.every((event, index) => event.sequence_number === index), "Responses acquisition did not capture a contiguous native sequence");
  const { model, usage } = native.response;
  assert.ok(model === responsesConfig.model || (model.startsWith(`${responsesConfig.model}-`) && /^\d{4}-\d{2}-\d{2}$/.test(model.slice(responsesConfig.model.length + 1))),
    "native Responses model does not match the approved model");
  assert.ok(usage.output_tokens <= outputBudget, "native Responses usage exceeds the approved output budget");
  return native;
}

export function checkResponsesAcquisition(bytes: Buffer, value: unknown) {
  let events: unknown[];
  try { events = officialStreamValues(bytes, openAIResponses.terminal); }
  catch { throw new Error("invalid Responses native SSE envelope"); }
  const native = checkResponsesNativeCase(events);
  const observedSDK = checkIncompleteResponse(value);
  assert.ok(isDeepStrictEqual(value, observedSDK), "stored Responses SDK observation is not canonical");
  assert.ok(isDeepStrictEqual(observedSDK, native), "recorded Responses SDK observation differs from native SSE");
  return observedSDK;
}

function expectedResponsesRequest(): RequestSnapshot {
  return { method: "POST", path: openAIResponses.path, headers: { authorization: "<redacted>", "content-type": "application/json" }, body: responsesRequest() };
}

export function loadResponsesCase(root: string, version: string) {
  const dir = responsesDirectory(root);
  assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", inputFile, ...acquisitionFiles].sort(), "expected one complete Responses acquisition");
  const { bytes, inputs, model, observedSDK } = readAcquisition(dir, version, [inputFile], { protocol: openAIResponses, client: responsesClient });
  let config: ReturnType<typeof parseConfig>;
  try { config = parseConfig(bytes["config.yaml"].toString("utf8"), "Responses acquisition config"); }
  catch { throw new Error("invalid Responses acquisition config"); }
  assert.ok(isDeepStrictEqual(config, responsesConfig), "unexpected Responses acquisition config");
  assert.ok(model === responsesConfig.model, "unexpected Responses acquisition model");
  let recordedRequests: RequestSnapshot[];
  try { recordedRequests = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8")); }
  catch { throw new Error("invalid Responses native request snapshot JSON"); }
  assert.ok(isDeepStrictEqual(recordedRequests, [expectedResponsesRequest()]), "Responses acquisition native request differs from the approved profile");
  const capture = checkResponsesAcquisition(bytes[inputFile], observedSDK);
  return { fixture: { unary: false, responses: [bytes[inputFile]] }, observedSDK: capture, inputs, version };
}

export async function replayResponsesCase(recording: ReturnType<typeof loadResponsesCase>) {
  verifyResponsesReferenceVersion(recording.version);
  const token = "responses-direct-replay-token";
  const server = await startReplayServer(openAIResponses.provider, undefined, request => {
    assert.ok(request.headers.authorization === `Bearer ${token}` && !request.headers["x-api-key"], "unexpected direct replay credential role");
  });
  try {
    const session = server.activate(responsesSelector, recording.fixture);
    const capture = checkIncompleteResponse(await captureIncompleteResponse({ baseURL: `${server.url}/v1`, token, request: responsesRequest() }, AbortSignal.timeout(10_000)));
    server.deactivate();
    assert.deepEqual(replayRequestErrors(session), []);
    const requests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
    assert.ok(isDeepStrictEqual(requests, [expectedResponsesRequest()]), "direct Responses native request differs from the approved profile");
    assert.deepEqual(server.stray, []);
    assert.ok(isDeepStrictEqual(capture, recording.observedSDK), "direct Responses replay differs from the acquired SDK observation");
    return capture;
  } finally { await server.close(); }
}
