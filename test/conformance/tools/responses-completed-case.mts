import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { isDeepStrictEqual } from "node:util";
import Ajv from "ajv";
import type OpenAI from "openai";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot } from "./common.mts";
import { acquisitionFiles, acquisitionMetadataFile, acquisitionRequestFile, acquisitionSDKFile, officialResponseLimit,
  officialStreamValues, openAICompletedResponses, readAcquisition } from "./official-profile.mts";
import { replayRequestErrors, startReplayServer } from "./replay.mts";
import { captureCompletedResponse, type CompletedResponseCapture, nativeCompletedResponse } from "./responses-completed.mts";
import { responsesClient, responsesDirectory } from "./responses-output-limit-case.mts";
import { verifyResponsesReferenceVersion } from "./responses-sdk.mts";

const cases = Object.freeze({
  "openai/recorded/responses-completed-text": { kind: "text", count: 1, prompt: "Reply with exactly the word BLUE." },
  "openai/recorded/responses-sequential-function": { kind: "function", count: 2,
    prompt: "Call echo_marker with marker blue. Then reply with exactly the receipt from its result." },
  "openai/recorded/responses-strict-json": { kind: "json", count: 1, prompt: "Return a JSON object with color blue and count 2." },
} as const);
export type CompletedResponsesSelector = keyof typeof cases;

export function isCompletedResponsesSelector(value: string | null): value is CompletedResponsesSelector {
  return value !== null && Object.hasOwn(cases, value);
}

const model = "gpt-4.1-mini";
export const completedResponsesOutputBudget = 64;
export const responsesRequestLimit = 4_096;
const functionName = "echo_marker";
const receipt = "blue-echo-ok";
const functionSchema = { type: "object", properties: { marker: { type: "string", enum: ["blue"] } }, required: ["marker"], additionalProperties: false };
const jsonSchema = { type: "object", properties: { color: { type: "string", enum: ["blue"] }, count: { type: "integer", enum: [2] } },
  required: ["color", "count"], additionalProperties: false };
const ajv = new Ajv();
const validateFunction = ajv.compile(functionSchema);
const validateJSON = ajv.compile(jsonSchema);

export function completedResponsesCase(selector: CompletedResponsesSelector) {
  assert.ok(isCompletedResponsesSelector(selector), "unknown completed Responses selector");
  const { count, prompt } = cases[selector];
  return { count, config: { model, prompt, maxRetries: 0 }, inputFiles: count === 1 ? ["input.sse"] : ["input-1.sse", "input-2.sse"] };
}

export function completedResponsesFileLimits(selector: CompletedResponsesSelector): Readonly<Record<string, number>> {
  const { count, inputFiles } = completedResponsesCase(selector);
  return { "config.yaml": responsesRequestLimit, [acquisitionMetadataFile]: responsesRequestLimit,
    [acquisitionRequestFile]: count * (responsesRequestLimit + 512), [acquisitionSDKFile]: 512 * 1024,
    ...Object.fromEntries(inputFiles.map(name => [name, officialResponseLimit])) };
}

export function completedResponsesRequest(selector: CompletedResponsesSelector, index: number, previous?: CompletedResponseCapture) {
  const { count, config } = completedResponsesCase(selector);
  assert.ok(index === 0 || (index === 1 && count === 2 && previous), "completed Responses request is not an allowed turn");
  const input: OpenAI.Responses.ResponseInput = [{ role: "user", content: [{ type: "input_text", text: config.prompt }] }];
  if (index === 1) {
    const call = previous?.response.output[0];
    assert.ok(call?.type === "function_call" && call.name === functionName, "completed Responses continuation requires the observed function call");
    parsePublicJSON(call.arguments, validateFunction, "completed Responses continuation requires unambiguous public function arguments");
    input.push({ type: "function_call", call_id: call.call_id, name: call.name, arguments: call.arguments },
      { type: "function_call_output", call_id: call.call_id, output: JSON.stringify({ receipt }) });
  }
  const kind = cases[selector].kind;
  const request: OpenAI.Responses.ResponseCreateParamsStreaming = {
    model, input, stream: true, store: false, max_output_tokens: completedResponsesOutputBudget,
    ...(kind === "function" ? {
      tools: [{ type: "function", name: functionName, description: "Returns a receipt for the public marker.", parameters: functionSchema, strict: true }],
      tool_choice: index === 0 ? { type: "function", name: functionName } : "none",
      parallel_tool_calls: false,
    } : {}),
    ...(kind === "json" ? { text: { format: { type: "json_schema", name: "public_color_count", schema: jsonSchema, strict: true } } } : {}),
  };
  assert.ok(Buffer.byteLength(JSON.stringify(request)) <= responsesRequestLimit, "completed Responses request exceeds its byte limit");
  return { ...request } satisfies Record<string, unknown>;
}

function parseJSON(text: string): unknown {
  try { return JSON.parse(text); }
  catch { throw new Error("invalid JSON in completed Responses observation"); }
}

function parsePublicJSON(text: string, validate: (value: unknown) => boolean, message: string): unknown {
  const parsed = parseJSON(text);
  assert.ok(validate(parsed) && text.replace(/[ \t\r\n]/g, "") === JSON.stringify(parsed), message);
  return parsed;
}

export function checkCompletedResponsesNative(selector: CompletedResponsesSelector, index: number, values: readonly unknown[]): CompletedResponseCapture {
  const native = nativeCompletedResponse(values);
  const response = native.response;
  assert.ok(response.model === model || /^gpt-4\.1-mini-\d{4}-\d{2}-\d{2}$/.test(response.model), "unexpected completed Responses model");
  assert.ok(response.usage.output_tokens <= completedResponsesOutputBudget, "completed Responses usage exceeds the output budget");
  const output = response.output[0];
  const { kind, count } = cases[selector];
  assert.ok(index >= 0 && index < count, "unexpected completed Responses turn");
  let parsed: unknown = null;
  if (kind === "function" && index === 0) {
    assert.ok(output.type === "function_call" && output.name === functionName, "completed Responses function call did not match the strict declaration");
    parsed = parsePublicJSON(output.arguments, validateFunction, "completed Responses function arguments did not match the strict declaration");
  } else {
    assert.ok(output.type === "message", "completed Responses final turn requires a text item");
    if (kind === "json") parsed = parsePublicJSON(native.outputText, validateJSON, "completed Responses output does not match the strict JSON schema");
    else assert.ok(native.outputText.trim() === (kind === "text" ? "BLUE" : receipt), "completed Responses final text did not match the public marker");
  }
  return { ...native, parsed };
}

function completedResponsesNative(selector: CompletedResponsesSelector, index: number, bytes: Buffer) {
  let events: unknown[];
  try { events = officialStreamValues(bytes, openAICompletedResponses.terminal); }
  catch { throw new Error("invalid completed Responses native SSE envelope"); }
  return checkCompletedResponsesNative(selector, index, events);
}

export function checkCompletedResponsesAcquisition(selector: CompletedResponsesSelector, index: number, bytes: Buffer, observed: unknown) {
  const native = completedResponsesNative(selector, index, bytes);
  assert.ok(isDeepStrictEqual(observed, native), "completed Responses SDK observation differs from native SSE");
  return native;
}

export async function runCompletedResponses(selector: CompletedResponsesSelector,
  invoke: (request: Record<string, unknown>) => Promise<CompletedResponseCapture>) {
  const captures: CompletedResponseCapture[] = [];
  const { count } = completedResponsesCase(selector);
  for (let index = 0; index < count; index++) {
    const capture = await invoke(completedResponsesRequest(selector, index, captures.at(-1)));
    assert.ok(capture.response.id !== captures.at(-1)?.response.id, "completed Responses continuation reused a response ID");
    captures.push(capture);
  }
  return captures;
}

function requestSnapshot(selector: CompletedResponsesSelector, index: number, previous?: CompletedResponseCapture): RequestSnapshot {
  return { method: "POST", path: openAICompletedResponses.path, headers: { authorization: "<redacted>", "content-type": "application/json" },
    body: completedResponsesRequest(selector, index, previous) };
}

export function loadCompletedResponsesCase(root: string, selector: CompletedResponsesSelector, version: string) {
  const { count, config, inputFiles } = completedResponsesCase(selector);
  const dir = responsesDirectory(root, selector);
  assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", ...inputFiles, ...acquisitionFiles].sort(), "expected one complete successful Responses acquisition");
  const { bytes, inputs, model, observedSDK } = readAcquisition(dir, version, inputFiles, {
    protocol: openAICompletedResponses, client: responsesClient, fileLimits: completedResponsesFileLimits(selector),
  });
  let recordedConfig: ReturnType<typeof parseConfig>;
  let requests: RequestSnapshot[];
  try {
    recordedConfig = parseConfig(bytes["config.yaml"].toString("utf8"), "completed Responses config");
    requests = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  } catch { throw new Error("invalid completed Responses config or native request snapshot"); }
  assert.ok(isDeepStrictEqual(recordedConfig, config) && model === config.model, "unexpected completed Responses acquisition config or model");
  assert.ok(Array.isArray(observedSDK) && observedSDK.length === count, "missing completed Responses SDK exchanges");
  const responses = inputFiles.map(name => bytes[name]);
  const captures = responses.map((body, index) => checkCompletedResponsesAcquisition(selector, index, body, observedSDK[index]));
  assert.equal(new Set(captures.map(capture => capture.response.id)).size, count, "completed Responses reused a response ID");
  const expectedRequests = captures.map((_, index) => requestSnapshot(selector, index, captures[index - 1]));
  assert.ok(isDeepStrictEqual(requests, expectedRequests), "completed Responses native request snapshots differ from the approved turns");
  return { selector, fixture: { unary: false, responses }, observedSDK: captures, requests, inputs, version };
}

export async function replayCompletedResponsesCase(recording: ReturnType<typeof loadCompletedResponsesCase>) {
  verifyResponsesReferenceVersion(recording.version);
  const token = "responses-completed-replay-token";
  let index = 0;
  const server = await startReplayServer(openAICompletedResponses.provider, undefined, (request, body) => {
    assert.ok(request.headers.authorization === `Bearer ${token}` && !request.headers["x-api-key"], "unexpected direct replay credential role");
    const expected = recording.requests[index++];
    assert.ok(expected && request.method === expected.method && request.url === expected.path &&
      request.headers["content-type"] === expected.headers["content-type"] && body.length <= responsesRequestLimit &&
      isDeepStrictEqual(parseJSON(body.toString("utf8")), expected.body), "unexpected completed Responses replay request");
  });
  try {
    const session = server.activate(recording.selector, recording.fixture);
    const signal = AbortSignal.timeout(10_000);
    const captures = await runCompletedResponses(recording.selector, request => captureCompletedResponse({ baseURL: `${server.url}/v1`, token, request }, signal));
    server.deactivate();
    assert.deepEqual(replayRequestErrors(session), []);
    assert.deepEqual(server.stray, []);
    const requests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
    assert.ok(isDeepStrictEqual(requests, recording.requests), "completed Responses replay sent different native requests");
    assert.ok(isDeepStrictEqual(captures, recording.observedSDK), "completed Responses replay differs from the acquired SDK observation");
    return captures;
  } finally { await server.close(); }
}
