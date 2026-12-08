import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readdirSync, readFileSync } from "node:fs";
import { basename, join } from "node:path";
import { createRequire } from "node:module";
import type { IncomingHttpHeaders } from "node:http";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot, type TestCase } from "./common.mts";
import { fixtureResponse, replayInputFiles } from "./replay.mts";

const backend = "openai-compatible";
export const chatAPI = "openai-chat-completions";
export const chatDrivers = ["openai-go", "openai-node"] as const;
export const chatExpectedFile = "expected-inbound-chat.json";
export const chatAlias = "chat";

export function verifyChatReferenceVersion(version: string) {
  const installed = createRequire(import.meta.url)("openai/version").VERSION;
  assert.equal(installed, version, "installed official OpenAI client must match the manifest pin");
}

export interface DriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
}

export interface ChatCapture {
  id: string;
  model: string;
  created: number;
  choices: { index: number; text: string; tools: { id: string; name: string; arguments: string }[] }[];
  finishes: { index: number; reason: string }[];
  usage: { prompt: number; completion: number; total: number }[];
  completed: boolean;
  error?: string;
}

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
  if (!cases.length) throw new Error("no recorded Chat cases");
  return cases.sort((a, b) => a.name.localeCompare(b.name));
}

function inputBytes(dir: string, file: string) {
  const path = join(dir, file);
  if (!lstatSync(path).isFile()) throw new Error(`not a regular recorded case file: ${path}`);
  return readFileSync(path);
}

function object(value: unknown, label: string): Record<string, unknown> {
  assert.ok(value && typeof value === "object" && !Array.isArray(value), label);
  return value as Record<string, unknown>;
}

export function loadChatCase(tc: TestCase) {
  assert.ok(tc.provider === backend && tc.name === `${backend}/recorded/${basename(tc.dir)}`, "not an OpenAI-compatible recorded case");
  const input = "input.chunks.txt";
  assert.deepEqual(replayInputFiles(tc.dir), [input], `expected one recorded streaming input for ${tc.name}`);
  const requestFile = "expected-requests.jsonl";
  const bytes = Object.fromEntries(["config.yaml", input, requestFile].map(file => [file, inputBytes(tc.dir, file)]));
  const inputs = Object.fromEntries(Object.entries(bytes).map(([file, data]) => [file, createHash("sha256").update(data).digest("hex")]));
  const config = parseConfig(bytes["config.yaml"].toString("utf8"), join(tc.dir, "config.yaml"));
  assert.ok(config.operation !== "generate" && !config.expectStreamError && !config.expectOutputValidationError, "unsupported recorded Chat scenario");
  const requests = parseRequestSnapshots(bytes[requestFile].toString("utf8"));
  assert.equal(requests.length, 1, "expected one recorded native request");
  const [recorded] = requests;
  assert.equal(recorded.method, "POST");
  assert.equal(recorded.path, "/v1/chat/completions");
  const body = object(recorded.body, "recorded native request body");
  assert.equal(body.model, config.model, "recorded model differs from fixture config");
  assert.equal(body.stream, true, "expected a streaming native request");
  assert.ok(Array.isArray(body.messages) && body.messages.length, "expected native messages");
  assert.ok(body.store === undefined || body.store === false, "Chat requires storage disabled");
  const referenceRequest = { ...body, store: false };
  if (body.tools !== undefined) {
    assert.ok(Array.isArray(body.tools), "expected a tools array");
    Object.assign(referenceRequest, { tools: body.tools.map(raw => {
      const tool = object(raw, "Chat tool");
      assert.equal(tool.type, "function");
      const fn = object(tool.function, "Chat function declaration");
      assert.ok(fn.strict === undefined || typeof fn.strict === "boolean", "invalid recorded function strictness");
      return { ...tool, function: { ...fn, strict: fn.strict === undefined ? false : fn.strict } };
    }) });
  }
  const fixture = { unary: false, responses: [fixtureResponse(bytes[input], tc.provider, join(tc.dir, input))] };
  return { tc, model: config.model, supportsStructuredOutputs: config.responseFormat !== undefined,
    inputs, request: body, recorded: { ...recorded, body: referenceRequest }, referenceRequest, fixture };
}

export function mountedChatRequest(recording: ReturnType<typeof loadChatCase>) {
  return { ...recording.request, model: chatAlias };
}

export function checkBackendBearer(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers.authorization === `Bearer ${key}`, "native request did not use the backend bearer credential");
}

export function checkChatCapture(value: unknown): asserts value is ChatCapture {
  const capture = object(value, "invalid Chat SDK driver capture");
  assert.equal(capture.error, undefined, "Chat SDK stream error");
  assert.equal(capture.completed, true, "Chat SDK did not complete");
  assert.ok(typeof capture.id === "string" && capture.id && typeof capture.model === "string" && capture.model && typeof capture.created === "number", "missing native response identity");
  assert.ok(Array.isArray(capture.choices) && capture.choices.length === 1, "expected one assembled Chat choice");
  assert.ok(Array.isArray(capture.finishes) && capture.finishes.length === 1, "expected one Chat terminal choice");
  assert.ok(Array.isArray(capture.usage) && capture.usage.length === 1, "expected one Chat usage result");
  const [choice] = capture.choices;
  assert.equal(choice.index, 0, "unexpected assembled choice index");
  assert.ok(typeof choice.text === "string" && Array.isArray(choice.tools), "invalid assembled choice");
  for (const tool of choice.tools) {
    assert.ok(typeof tool.id === "string" && tool.id && typeof tool.name === "string" && tool.name &&
      typeof tool.arguments === "string", "invalid assembled function call");
  }
  const [terminal] = capture.finishes;
  assert.ok(terminal.index === choice.index && typeof terminal.reason === "string" && terminal.reason, "invalid Chat terminal choice");
  const { prompt, completion, total } = capture.usage[0];
  assert.ok([prompt, completion, total].every(n => Number.isSafeInteger(n) && n >= 0), "invalid Chat usage");
}

export function loadChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string): ChatExpectation {
  const expected = JSON.parse(inputBytes(recording.tc.dir, chatExpectedFile).toString("utf8")) as ChatExpectation;
  assert.deepEqual(expected.reference, { client: "openai-node", version }, "stale Chat reference SDK; regenerate the direct expectation");
  assert.deepEqual(expected.inputs, recording.inputs, "stale Chat recording/config/request digest; regenerate the direct expectation");
  assert.deepEqual(expected.nativeRequest, recording.recorded, "direct Chat request differs from the explicit recording request contract");
  checkChatCapture(expected.capture);
  return expected;
}
