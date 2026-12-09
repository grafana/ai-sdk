import assert from "node:assert/strict";
import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import { z } from "zod";
import { parseConfig, parseRequestSnapshots, type Config, type RequestSnapshot, type TestCase } from "./common.mts";
import { messagesAPIVersion, messagesExchangeCount, messagesPath, messagesRequestForRecording } from "./gateway-messages-client.mts";
import { createMessagesContinuation } from "./gateway-messages-continuation.mts";
import { acquisitionRequestFile, anthropicMessages, readAcquisition } from "./official-profile.mts";
import { fixtureResponse, replayInputFiles } from "./replay.mts";

export const messagesAPI = anthropicMessages.name;
export const messagesAlias = "messages";
export const messagesDrivers = ["anthropic-go", "anthropic-node"] as const;
export const messagesExpectedFile = "expected-inbound-messages.json";
const referenceClient = "anthropic-node";

export function discoverMessagesCases(root: string): TestCase[] {
  const dir = join(root, "anthropic", "recorded");
  if (!existsSync(dir)) return [];
  assert.ok(lstatSync(dir).isDirectory(), "Messages acquisition directory must be regular");
  return readdirSync(dir, { withFileTypes: true }).filter(entry => entry.isDirectory() || entry.isSymbolicLink()).map(entry => {
    assert.ok(entry.isDirectory(), "Messages acquisition case must be a regular directory");
    return { name: `anthropic/recorded/${entry.name}`, provider: anthropicMessages.provider, dir: join(dir, entry.name) };
  }).sort((a, b) => a.name.localeCompare(b.name));
}

const stableMessage = z.object({
  model: z.string().min(1), id: z.string().min(1), role: z.literal("assistant"), stopReason: z.string().min(1),
  stopSequence: z.string().nullable(), usage: z.array(z.number().int().nonnegative()).length(4),
  content: z.array(z.discriminatedUnion("type", [
    z.object({ type: z.literal("text"), text: z.string().optional() }),
    z.object({ type: z.literal("tool_use"), id: z.string().min(1), name: z.string().min(1), input: z.record(z.string(), z.unknown()) }),
  ])),
});
const messagesCapture = z.object({
  completed: z.literal(true), error: z.undefined().optional(), message: stableMessage,
  events: z.array(z.object({ type: z.string().min(1), index: z.number().int().nonnegative().optional(), delta: z.string().optional() })),
  requests: z.array(z.object({ method: z.literal("POST"), path: z.string(), credential: z.literal("bearer"), status: z.literal(200), model: z.string() })).length(1),
});

export type MessagesCapture = z.infer<typeof messagesCapture>;

export function checkMessagesCredential(headers: IncomingHttpHeaders, key: string, direct: boolean) {
  assert.ok(direct ? headers.authorization === `Bearer ${key}` && !headers["x-api-key"]
    : headers["x-api-key"] === key && !headers.authorization, "unexpected Messages native credential role");
  assert.equal(headers["anthropic-version"], messagesAPIVersion, "unexpected Messages API version");
}

function observeMessagesCapture(value: unknown, config: Config, prefix: string, requestedModel: string, returnedModel: string) {
  const capture = messagesCapture.parse(value);
  assert.equal(capture.requests[0].path, `${prefix}${messagesPath}`, "unexpected Messages route");
  assert.equal(capture.requests[0].model, requestedModel, "unexpected serialized Messages model");
  assert.equal(capture.message.model, returnedModel, "unexpected Messages response model");
  assert.ok(capture.message.content.some(block => block.type === "tool_use" || block.text), "expected observable Messages content");
  if (!Object.keys(config.tools ?? {}).length) {
    assert.ok(capture.message.content.every(block => block.type === "text"), "unexpected tool in Messages text profile");
  }
  if (config.operation === "generate") {
    assert.deepEqual(capture.events, [], "unary Messages response cannot have stream events");
    return capture;
  }
  assert.equal(capture.events[0]?.type, "message_start", "missing Messages start event");
  assert.equal(capture.events.at(-1)?.type, "message_stop", "missing final Messages stop event");
  assert.equal(capture.events.filter(event => event.type === "message_stop").length, 1, "expected one Messages stop event");
  const open = new Set<number>();
  let next = 0;
  for (const event of capture.events) {
    switch (event.type) {
    case "content_block_start":
      assert.equal(event.index, next, "Messages block start needs the next index");
      open.add(next++);
      break;
    case "content_block_delta":
      assert.ok(event.index !== undefined && open.has(event.index), "Messages delta needs an open block");
      break;
    case "content_block_stop":
      assert.ok(event.index !== undefined && open.delete(event.index), "Messages stop needs an open block");
      break;
    case "message_delta":
    case "message_stop":
      assert.equal(open.size, 0, "Messages terminal event needs closed blocks");
      break;
    }
  }
  return capture;
}

function messagesCaptures(config: Config, value: unknown, prefix: string, requestedModel: string, returnedModel: string) {
  const count = messagesExchangeCount(config);
  if (count === 1) return observeMessagesCapture(value, config, prefix, requestedModel, returnedModel);
  assert.ok(Array.isArray(value) && value.length === count, "Messages SDK observations differ from declared exchange count");
  return value.map(capture => observeMessagesCapture(capture, config, prefix, requestedModel, returnedModel));
}

export function checkDirectMessagesExchanges(config: Config, value: unknown) {
  return messagesCaptures(config, value, "", config.model, config.model);
}

export function checkMountedMessagesExchanges(config: Config, value: unknown, reference: MessagesCapture | MessagesCapture[], prefix: string, catalogID: string) {
  const actual = messagesCaptures(config, value, prefix, messagesAlias, catalogID);
  const captures = Array.isArray(actual) ? actual : [actual];
  const expected = Array.isArray(reference) ? reference : [reference];
  const lifecycle = (capture: MessagesCapture) => capture.events.filter(event => event.type !== "content_block_delta");
  assert.equal(captures.length, expected.length, "Messages mounted exchange count differs from direct SDK observation");
  for (const [i, capture] of captures.entries()) {
    const message = { ...expected[i].message, model: catalogID, ...(config.operation === "generate" ? { stopSequence: null } : {}) };
    assert.deepEqual(capture.message, message, `Messages mounted result differs from direct SDK observation at exchange ${i + 1}`);
    assert.deepEqual(lifecycle(capture), lifecycle(expected[i]), `Messages mounted lifecycle differs from direct SDK observation at exchange ${i + 1}`);
  }
}

export function loadMessagesCase(tc: TestCase, version: string) {
  assert.equal(tc.provider, anthropicMessages.provider);
  const files = replayInputFiles(tc.dir);
  const { bytes, inputs, model, observedSDK } = readAcquisition(tc.dir, version, files, { protocol: anthropicMessages, client: referenceClient });
  const config = parseConfig(bytes["config.yaml"].toString("utf8"), join(tc.dir, "config.yaml"));
  const request = messagesRequestForRecording(config);
  const count = messagesExchangeCount(config);
  const unary = config.operation === "generate";
  assert.deepEqual(files, unary ? ["input.response.json"] : count === 1 ? ["input.chunks.txt"] :
    Array.from({ length: count }, (_, i) => `input-${i + 1}.chunks.txt`), "Messages recording files differ from declared operation and count");
  assert.equal(model, request.model, "acquisition model differs from declared Messages input");
  const captures = checkDirectMessagesExchanges(config, observedSDK);
  const next = createMessagesContinuation(config);
  const bodies: Record<string, unknown>[] = [request];
  if (Array.isArray(captures)) {
    for (let i = 1; i < count; i++) bodies.push(next(bodies[i - 1], captures[i - 1], i + 1 === count));
  }
  const recorded = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  assert.deepEqual(recorded, bodies.map(body => ({ method: "POST", path: messagesPath, headers: {
    "x-api-key": "<redacted>", "anthropic-version": messagesAPIVersion, "content-type": "application/json",
  }, body })), "acquired native request differs from the approved Messages profile");
  const fixture = { unary, responses: files.map(file => unary ? bytes[file] : fixtureResponse(bytes[file], tc.provider, join(tc.dir, file))) };
  return { tc, config, model, inputs, observedSDK: captures, request, nativeRequest: count === 1 ? recorded[0] : recorded, fixture };
}

export function checkMountedMessagesRequests(actual: RequestSnapshot[], reference: RequestSnapshot | RequestSnapshot[]) {
  const expected = Array.isArray(reference) ? reference : [reference];
  assert.equal(actual.length, expected.length, "Messages native request count differs from acquisition");
  const shape = z.looseObject({ messages: z.array(z.looseObject({ role: z.string(), content: z.unknown() })) });
  const differences: { exchange: number; message: number; wire: "string-to-text-block" }[] = [];
  for (const [index, { method, path, headers, body }] of actual.entries()) {
    const recorded = expected[index];
    const native = shape.parse(body);
    const live = shape.parse(recorded.body);
    const messages = live.messages.map((message, i) => {
      if (typeof message.content !== "string" || !Array.isArray(native.messages[i]?.content)) return message;
      differences.push({ exchange: index + 1, message: i, wire: "string-to-text-block" });
      return { ...message, content: [{ type: "text", text: message.content }] };
    });
    assert.deepEqual({ method, path, headers, body }, { ...recorded, body: { ...live, messages } },
      `Messages native request differs from acquisition at exchange ${index + 1}`);
  }
  return differences;
}

export function directMessagesRequest(recording: ReturnType<typeof loadMessagesCase>) {
  const project = (request: RequestSnapshot) => ({ ...request, headers: {
    "anthropic-version": messagesAPIVersion, "content-type": "application/json", authorization: "<redacted>",
  } });
  return Array.isArray(recording.nativeRequest) ? recording.nativeRequest.map(project) : project(recording.nativeRequest);
}

export interface MessagesExpectation {
  reference: { client: typeof referenceClient; version: string };
  inputs: Record<string, string>;
  capture: MessagesCapture | MessagesCapture[];
  nativeRequest: RequestSnapshot | RequestSnapshot[];
}

export function loadMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string): MessagesExpectation {
  const path = join(recording.tc.dir, messagesExpectedFile);
  assert.ok(lstatSync(path).isFile(), "not a regular Messages expectation file");
  const expected = JSON.parse(readFileSync(path, "utf8")) as MessagesExpectation;
  assert.deepEqual(expected.reference, { client: referenceClient, version }, "stale Messages SDK pin; regenerate offline");
  assert.deepEqual(expected.inputs, recording.inputs, "stale Messages acquisition digests; regenerate offline");
  assert.deepEqual(expected.nativeRequest, directMessagesRequest(recording), "Messages expectation has a different native request from acquisition");
  assert.deepEqual(checkDirectMessagesExchanges(recording.config, expected.capture), recording.observedSDK, "Messages expectation differs from live SDK observation");
  return expected;
}
