import assert from "node:assert/strict";
import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { join } from "node:path";
import { z } from "zod";
import { parseConfig, parseRequestSnapshots, type Config, type RequestSnapshot, type TestCase } from "./common.mts";
import { messagesExchangeCount, messagesPath, messagesProtocolForRequest, messagesRequestForRecording } from "./gateway-messages-client.mts";
import { createMessagesContinuation } from "./gateway-messages-continuation.mts";
import { checkMessagesStreamEnd, checkMessagesToolInputs, messagesEvent, messagesScenarioProfile } from "./gateway-messages-profile.mts";
import { acquisitionRequestFile, anthropicMessages, officialStreamValues, readAcquisition } from "./official-profile.mts";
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
  events: z.array(messagesEvent),
  requests: z.array(z.object({ method: z.literal("POST"), path: z.string(), credential: z.literal("bearer"), status: z.literal(200), model: z.string() })).length(1),
});

export type MessagesCapture = z.infer<typeof messagesCapture>;

export function checkMessagesCredential(headers: IncomingHttpHeaders, key: string, direct: boolean,
  protocol: { requestHeaders: Readonly<Record<string, string>> }) {
  assert.ok(direct ? headers.authorization === `Bearer ${key}` && !headers["x-api-key"]
    : headers["x-api-key"] === key && !headers.authorization, "unexpected Messages native credential role");
  for (const name of ["anthropic-version", "anthropic-beta"]) {
    assert.equal(headers[name], protocol.requestHeaders[name], `unexpected Messages ${name} header`);
  }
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
  checkMessagesStreamEnd(capture.events);
  checkMessagesToolInputs(capture.message.content, capture.events);
  const open = new Set<number>();
  let next = 0;
  let finishing = false;
  for (const event of capture.events) {
    switch (event.type) {
    case "content_block_start":
      assert.equal(finishing, false, "Messages content cannot start after a terminal delta");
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
      finishing = true;
      break;
    }
  }
  return capture;
}

function messagesCaptures(config: Config, value: unknown, prefix: string, requestedModel: string, returnedModel: string) {
  const count = messagesExchangeCount(config);
  const values = count === 1 ? [value] : value;
  assert.ok(Array.isArray(values) && values.length === count, "Messages SDK observations differ from declared exchange count");
  const captures = values.map(capture => observeMessagesCapture(capture, config, prefix, requestedModel, returnedModel));
  const profile = messagesScenarioProfile(config);
  if (profile.stopReason) {
    const terminal = captures[count - 1].message;
    assert.equal(terminal.stopReason, profile.stopReason, "Messages terminal stop reason was not observed");
    assert.ok(terminal.content.every(block => block.type === "text"), "expected a final Messages text turn without tool calls");
    if (profile.stopReason === "stop_sequence" && prefix === "") {
      assert.ok(terminal.stopSequence !== null && profile.stop_sequences?.includes(terminal.stopSequence),
        "Messages native response did not identify a declared stop sequence");
    }
  }
  return count === 1 ? captures[0] : captures;
}

export function checkDirectMessagesExchanges(config: Config, value: unknown) {
  return messagesCaptures(config, value, "", config.model, config.model);
}

export function checkMountedMessagesExchanges(config: Config, value: unknown, reference: MessagesCapture | MessagesCapture[], prefix: string, catalogID: string) {
  const actual = messagesCaptures(config, value, prefix, messagesAlias, catalogID);
  const captures = Array.isArray(actual) ? actual : [actual];
  const expected = Array.isArray(reference) ? reference : [reference];
  const lifecycle = (capture: MessagesCapture) => capture.events.filter(event => event.type !== "content_block_delta")
    .map(({ type, index }) => ({ type, ...(index === undefined ? {} : { index }) }));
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
  const configPath = join(tc.dir, "config.yaml");
  const parse = (bytes: Buffer) => parseConfig(bytes.toString("utf8"), configPath);
  const { bytes, inputs, model, observedSDK } = readAcquisition(tc.dir, version, files, { protocol: anthropicMessages, client: referenceClient,
    headersForConfig: config => messagesProtocolForRequest(messagesRequestForRecording(parse(config))).requestHeaders,
  });
  const config = parse(bytes["config.yaml"]);
  const request = messagesRequestForRecording(config);
  const protocol = messagesProtocolForRequest(request);
  const count = messagesExchangeCount(config);
  const unary = config.operation === "generate";
  const suffix = files[0].endsWith(".sse") ? "sse" : "chunks.txt";
  assert.deepEqual(files, unary ? ["input.response.json"] : Array.from({ length: count }, (_, index) => `input${count > 1 ? `-${index + 1}` : ""}.${suffix}`),
    "Messages recording files differ from declared operation and count");
  assert.equal(model, request.model, "acquisition model differs from declared Messages input");
  const captures = checkDirectMessagesExchanges(config, observedSDK);
  const next = createMessagesContinuation(config);
  const bodies: Record<string, unknown>[] = [request];
  if (Array.isArray(captures)) {
    for (let i = 1; i < count; i++) bodies.push(next(bodies[i - 1], captures[i - 1], i + 1 === count));
  }
  const recorded = parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8"));
  assert.deepEqual(recorded, bodies.map(body => ({ method: "POST", path: messagesPath, headers: {
    "x-api-key": "<redacted>", ...protocol.requestHeaders, "content-type": "application/json",
  }, body })), "acquired native request differs from the approved Messages profile");
  const responses = files.map(file => {
    if (unary) return bytes[file];
    if (file.endsWith(".sse")) officialStreamValues(bytes[file], protocol.terminal);
    return fixtureResponse(bytes[file], tc.provider, join(tc.dir, file));
  });
  const fixture = { unary, responses };
  return { tc, config, model, inputs, observedSDK: captures, request, nativeRequest: count === 1 ? recorded[0] : recorded, fixture, protocol };
}

const messageShape = z.looseObject({ role: z.string(), content: z.unknown() });
const requestHistory = z.looseObject({ messages: z.array(messageShape) });
const plainTextBlocks = z.array(z.strictObject({ type: z.literal("text"), text: z.string() })).min(1);

function plainMessageBlocks(message: z.infer<typeof messageShape>) {
  if ((message.role !== "user" && message.role !== "assistant") || Object.keys(message).length !== 2) return undefined;
  if (typeof message.content === "string") return [{ type: "text" as const, text: message.content }];
  const blocks = plainTextBlocks.safeParse(message.content);
  return blocks.success ? blocks.data : undefined;
}

type WireDifference = { exchange: number; message: number } & (
  { wire: "string-to-text-block" } | { wire: "coalesced-same-role-text"; count: number }
);

export function checkMountedMessagesRequests(actual: RequestSnapshot[], reference: RequestSnapshot | RequestSnapshot[]) {
  const expected = Array.isArray(reference) ? reference : [reference];
  assert.equal(actual.length, expected.length, "Messages native request count differs from acquisition");
  const differences: WireDifference[] = [];
  for (const [index, { method, path, headers, body }] of actual.entries()) {
    const recorded = expected[index];
    const native = requestHistory.parse(body);
    const live = requestHistory.parse(recorded.body);
    const messages: typeof live.messages = [];
    for (let i = 0; i < live.messages.length; i++) {
      const message = live.messages[i];
      const blocks = plainMessageBlocks(message);
      let end = i + 1;
      if (blocks && live.messages.length !== native.messages.length) {
        for (; live.messages[end]?.role === message.role; end++) {
          const next = plainMessageBlocks(live.messages[end]);
          if (!next) break;
          blocks.push(...next);
        }
      }
      if (blocks && end > i + 1) {
        differences.push({ exchange: index + 1, message: i, wire: "coalesced-same-role-text", count: end - i });
        messages.push({ role: message.role, content: blocks });
        i = end - 1;
      } else if (blocks && typeof message.content === "string" && Array.isArray(native.messages[messages.length]?.content)) {
        differences.push({ exchange: index + 1, message: i, wire: "string-to-text-block" });
        messages.push({ ...message, content: blocks });
      } else messages.push(message);
    }
    assert.deepEqual({ method, path, headers, body }, { ...recorded, body: { ...live, messages } },
      `Messages native request differs from acquisition at exchange ${index + 1}`);
  }
  return differences;
}

export function directMessagesRequest(recording: ReturnType<typeof loadMessagesCase>) {
  const project = (request: RequestSnapshot) => ({ ...request, headers: {
    ...recording.protocol.requestHeaders, "content-type": "application/json", authorization: "<redacted>",
  } });
  return Array.isArray(recording.nativeRequest) ? recording.nativeRequest.map(project) : project(recording.nativeRequest);
}

export interface MessagesExpectation {
  reference: { client: typeof referenceClient; version: string };
  inputs: Record<string, string>;
  capture: MessagesCapture | MessagesCapture[];
  nativeRequest: RequestSnapshot | RequestSnapshot[];
}

export function readMessagesExpectation(dir: string, version: string, inputs: Record<string, string>): MessagesExpectation {
  const path = join(dir, messagesExpectedFile);
  assert.ok(lstatSync(path).isFile(), "not a regular Messages expectation file");
  const expected = JSON.parse(readFileSync(path, "utf8")) as MessagesExpectation;
  assert.deepEqual(expected.reference, { client: referenceClient, version }, "stale Messages SDK pin; regenerate offline");
  assert.deepEqual(expected.inputs, inputs, "stale Messages acquisition digests; regenerate offline");
  return expected;
}

export function loadMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string): MessagesExpectation {
  const expected = readMessagesExpectation(recording.tc.dir, version, recording.inputs);
  assert.deepEqual(expected.nativeRequest, directMessagesRequest(recording), "Messages expectation has a different native request from acquisition");
  assert.deepEqual(checkDirectMessagesExchanges(recording.config, expected.capture), recording.observedSDK, "Messages expectation differs from live SDK observation");
  return expected;
}
