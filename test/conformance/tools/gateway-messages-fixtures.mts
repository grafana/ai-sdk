import assert from "node:assert/strict";
import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import { z } from "zod";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot, type TestCase } from "./common.mts";
import { messagesAPIVersion, messagesPath, messagesRequestForRecording } from "./gateway-messages-client.mts";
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

function observeMessagesCapture(value: unknown, prefix: string, requestedModel: string, returnedModel: string) {
  const capture = messagesCapture.parse(value);
  assert.equal(capture.requests[0].path, `${prefix}${messagesPath}`, "unexpected Messages route");
  assert.equal(capture.requests[0].model, requestedModel, "unexpected serialized Messages model");
  assert.equal(capture.message.model, returnedModel, "unexpected Messages response model");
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

export function checkDirectMessagesCapture(value: unknown, model: string) {
  const capture = observeMessagesCapture(value, "", model, model);
  assert.ok(capture.message.content.some(block => block.type === "text" && block.text), "expected an observed text response");
  return capture;
}

export function checkMountedMessagesCapture(value: unknown, reference: MessagesCapture, prefix: string, catalogID: string) {
  const actual = observeMessagesCapture(value, prefix, messagesAlias, catalogID);
  assert.deepEqual(actual.message, { ...reference.message, model: catalogID }, "Messages mounted result differs from direct SDK observation");
  const lifecycle = (capture: MessagesCapture) => capture.events.filter(event => event.type !== "content_block_delta");
  assert.deepEqual(lifecycle(actual), lifecycle(reference), "Messages mounted lifecycle differs from direct SDK observation");
}

export function loadMessagesCase(tc: TestCase, version: string) {
  assert.equal(tc.provider, anthropicMessages.provider);
  assert.deepEqual(replayInputFiles(tc.dir), ["input.chunks.txt"], "initial Messages profile requires one real stream");
  const { bytes, inputs, model, observedSDK } = readAcquisition(tc.dir, version, ["input.chunks.txt"],
    { protocol: anthropicMessages, client: referenceClient });
  const config = parseConfig(bytes["config.yaml"].toString("utf8"), join(tc.dir, "config.yaml"));
  const request = messagesRequestForRecording(config);
  assert.equal(model, request.model, "acquisition model differs from declared Messages input");
  const recorded = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  assert.equal(recorded.length, 1, "expected one acquired Messages native request");
  assert.deepEqual(recorded[0], { method: "POST", path: messagesPath, headers: {
    "x-api-key": "<redacted>", "anthropic-version": messagesAPIVersion, "content-type": "application/json",
  }, body: request }, "acquired native request differs from the approved Messages profile");
  const fixture = { unary: false, responses: [fixtureResponse(bytes["input.chunks.txt"], tc.provider, join(tc.dir, "input.chunks.txt"))] };
  return { tc, config, model, inputs, observedSDK: checkDirectMessagesCapture(observedSDK, model), request, nativeRequest: recorded[0], fixture };
}

export function directMessagesRequest(recording: ReturnType<typeof loadMessagesCase>) {
  return { ...recording.nativeRequest, headers: { "anthropic-version": messagesAPIVersion, "content-type": "application/json", authorization: "<redacted>" } };
}

export interface MessagesExpectation {
  reference: { client: typeof referenceClient; version: string };
  inputs: Record<string, string>;
  capture: MessagesCapture;
  nativeRequest: RequestSnapshot;
}

export function loadMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string): MessagesExpectation {
  const path = join(recording.tc.dir, messagesExpectedFile);
  assert.ok(lstatSync(path).isFile(), "not a regular Messages expectation file");
  const expected = JSON.parse(readFileSync(path, "utf8")) as MessagesExpectation;
  assert.deepEqual(expected.reference, { client: referenceClient, version }, "stale Messages SDK pin; regenerate offline");
  assert.deepEqual(expected.inputs, recording.inputs, "stale Messages acquisition digests; regenerate offline");
  assert.deepEqual(expected.nativeRequest, directMessagesRequest(recording), "Messages expectation has a different native request from acquisition");
  assert.deepEqual(checkDirectMessagesCapture(expected.capture, recording.model), recording.observedSDK, "Messages expectation differs from live SDK observation");
  return expected;
}
