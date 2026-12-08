import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readdirSync, readFileSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { createRequire } from "node:module";
import { basename, join } from "node:path";
import { z } from "zod";
import { loadConfig, parseConfig, parseRequestSnapshots, type Config, type RequestSnapshot } from "./common.mts";
import { fixtureResponse, replayInputFiles } from "./replay.mts";

export const messagesAPI = "anthropic-messages";
export const messagesAlias = "messages";
export const messagesDrivers = ["anthropic-go", "anthropic-node"] as const;
export const messagesExpectedFile = "expected-inbound-messages.json";

export function verifyMessagesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("@anthropic-ai/sdk/version");
  assert.equal(VERSION, version, "installed official Anthropic SDK must match the manifest pin");
}

export function checkMessagesCredential(headers: IncomingHttpHeaders, key: string, direct: boolean) {
  assert.ok(direct ? headers.authorization === `Bearer ${key}` && !headers["x-api-key"]
    : headers["x-api-key"] === key && !headers.authorization, "native Messages request used the wrong credential role");
}

export interface MessagesCase {
  name: string;
  dir: string;
  provider: "anthropic";
  source: "recorded";
  config: Config;
  unsupported?: string;
}

function unsupported(config: Config) {
  if (config.providerTools || config.providerOptions || config.reasoning || config.headers) return "provider-specific tools, settings or headers";
  if (config.responseFormat || config.assertOutputValue || config.expectOutputValidationError) return "structured output outside the text and client-tool profile";
  if (config.approval || config.approvals || config.uiMessages || config.expectStreamError) return "approval, UI history or intentional failure profile";
  if (config.messages?.some(message => message.providerOptions || message.role === "tool" ||
    (typeof message.content !== "string" && message.content.some(block => block.type !== "text" || block.providerOptions)))) {
    return "seeded history outside plain system, user or assistant text";
  }
  if (Object.values(config.tools ?? {}).some(tool => !tool.mockResults?.length || tool.mockError || tool.modelOutput || tool.providerOptions || tool.needsApproval)) {
    return "client tools without fixture-owned result data or with unsupported options";
  }
}

export function discoverMessagesCases(root: string): MessagesCase[] {
  const recorded = join(root, "anthropic", "recorded");
  const cases = readdirSync(recorded, { withFileTypes: true }).filter(entry => entry.isDirectory() || entry.isSymbolicLink()).map((entry): MessagesCase => {
    if (!entry.isDirectory()) throw new Error(`recorded case must be a directory: ${entry.name}`);
    const dir = join(recorded, entry.name);
    const name = entry.name;
    const config = loadConfig(dir);
    return { name: `anthropic/recorded/${name}`, dir, provider: "anthropic", source: "recorded", config, unsupported: unsupported(config) };
  }).sort((a, b) => a.name.localeCompare(b.name));
  assert.ok(cases.some(tc => tc.unsupported === undefined), "no applicable recorded Messages cases");
  return cases;
}

function inputBytes(dir: string, file: string) {
  const path = join(dir, file);
  if (!lstatSync(path).isFile()) throw new Error(`not a regular recorded case file: ${path}`);
  return readFileSync(path);
}

const requestBody = z.looseObject({ model: z.string().min(1), max_tokens: z.number().int().positive(), stream: z.boolean().optional(), messages: z.array(z.unknown()).min(1) });
const requestSnapshot = z.object({ method: z.literal("POST"), path: z.literal("/v1/messages"), headers: z.record(z.string(), z.string()), body: requestBody });
const responseIdentity = z.object({ type: z.literal("message"), model: z.string().min(1), id: z.string().min(1) });
const messageStart = z.object({ type: z.literal("message_start"), message: responseIdentity });

export function loadMessagesCase(tc: MessagesCase) {
  assert.equal(tc.name, `anthropic/recorded/${basename(tc.dir)}`, "not an Anthropic recorded case");
  const names = replayInputFiles(tc.dir);
  const file = "expected-requests.jsonl";
  const bytes = Object.fromEntries(["config.yaml", file, ...names].map(name => [name, inputBytes(tc.dir, name)]));
  const inputs = Object.fromEntries(Object.entries(bytes).map(([name, data]) => [name, createHash("sha256").update(data).digest("hex")]));
  const config = parseConfig(bytes["config.yaml"].toString("utf8"), join(tc.dir, "config.yaml"));
  assert.equal(unsupported(config), undefined, `${tc.name}: unsupported Messages profile`);
  const recorded = parseRequestSnapshots(bytes[file].toString("utf8")).map(row => requestSnapshot.parse(row));
  assert.equal(recorded.length, names.length, `${tc.name}: one native request snapshot per recorded input`);
  const unary = names[0] === "input.response.json";
  assert.equal(unary, config.operation === "generate", `${tc.name}: config operation must match recorded response`);
  const responses = names.map((name, index) => {
    const data = bytes[name];
    const raw = data.toString("utf8");
    const { body: request } = recorded[index];
    assert.equal(request.model, config.model, `${tc.name}: native request model must match the fixture route`);
    assert.equal(request.stream === true, !unary, `${tc.name}: request mode must match the recorded response`);
    let response;
    if (unary) {
      response = responseIdentity.parse(JSON.parse(raw));
    } else {
      const events = raw.trim().split("\n").map(line => JSON.parse(line));
      const starts = events.filter(event => event.type === "message_start");
      assert.equal(starts.length, 1, `${tc.name}: each recorded stream must contain one message start`);
      response = messageStart.parse(starts[0]).message;
    }
    assert.equal(response.model, request.model, `${tc.name}: recorded response model differs from the request model`);
    return unary ? data : fixtureResponse(data, tc.provider, join(tc.dir, name));
  });
  return { tc, model: config.model, requests: recorded.map(row => row.body), recorded, fixture: { unary, responses }, inputs };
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

type MessagesCapture = z.infer<typeof messagesCapture>;

export interface MessagesExpectation {
  reference: { client: "anthropic-node"; version: string };
  inputs: Record<string, string>;
  captures: MessagesCapture[];
  nativeRequests: RequestSnapshot[];
}

export function observeMessagesCapture(value: unknown, unary: boolean, prefix: string, requestedModel: string, returnedModel: string) {
  const capture = messagesCapture.parse(value);
  const [request] = capture.requests;
  assert.equal(request.path, `${prefix}/v1/messages`, "unexpected Messages SDK route");
  assert.equal(request.model, requestedModel, "unexpected serialized Messages model");
  assert.equal(capture.message.model, returnedModel, "unexpected SDK response model");
  if (unary) assert.deepEqual(capture.events, [], "unexpected unary event stream");
  else {
    assert.equal(capture.events[0]?.type, "message_start", "missing Messages start event");
    assert.equal(capture.events.at(-1)?.type, "message_stop", "missing final Messages stop event");
    assert.equal(capture.events.filter(event => event.type === "message_stop").length, 1, "expected one Messages stop event");
  }
  return capture;
}

export function checkMountedMessagesCapture(value: unknown, expected: MessagesCapture, unary: boolean, prefix: string, catalogID: string) {
  const actual = observeMessagesCapture(value, unary, prefix, messagesAlias, catalogID);
  assert.deepEqual(actual.message, { ...expected.message, model: catalogID }, "assembled Messages response differs from the direct SDK reference");
  const lifecycle = (capture: MessagesCapture) => capture.events.filter(event => event.type !== "content_block_delta");
  assert.deepEqual(lifecycle(actual), lifecycle(expected), "Messages event lifecycle differs from the direct SDK reference");
}

function normalizedMessagesBody(value: unknown) {
  const body = requestBody.parse(value);
  return { ...body, messages: body.messages.map(item => {
    const message = z.looseObject({ role: z.string(), content: z.unknown() }).parse(item);
    if (!Array.isArray(message.content)) return message;
    return { ...message, content: message.content.map(item => {
      const block = z.looseObject({ type: z.string() }).parse(item);
      if (block.type === "tool_result" && typeof block.content === "string") {
        return { ...block, content: [{ type: "text", text: block.content }] };
      }
      if (block.type === "tool_use" && Object.keys(block.caller ?? {}).length === 1) {
        const caller = z.object({ type: z.literal("direct") }).safeParse(block.caller);
        if (caller.success) {
          const { caller: _caller, ...toolUse } = block;
          return toolUse;
        }
      }
      return block;
    }) };
  }) };
}

export function checkMessagesNativeRequests(actual: RequestSnapshot[], expected: RequestSnapshot[], recorded: RequestSnapshot[], direct: boolean) {
  assert.equal(actual.length, expected.length, "unexpected Messages native request count");
  for (const [index, request] of actual.entries()) {
    const reference = expected[index];
    assert.equal(request.method, reference.method, `Messages native method at exchange ${index + 1}`);
    assert.equal(request.path, reference.path, `Messages native path at exchange ${index + 1}`);
    assert.deepEqual(normalizedMessagesBody(request.body), normalizedMessagesBody(reference.body), `Messages native request at exchange ${index + 1}`);
    if (direct) {
      assert.equal(request.headers.authorization, "<redacted>", "expected separately checked direct SDK bearer authorization");
      assert.equal(request.headers["x-api-key"], undefined, "unexpected direct native API-key header");
      assert.equal(request.headers["content-type"], recorded[index].headers["content-type"], "unexpected direct Messages content type");
    } else {
      assert.deepEqual(request.headers, recorded[index].headers, `Messages outbound native header contract at exchange ${index + 1}`);
    }
  }
}

export function loadMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string): MessagesExpectation {
  const expected = JSON.parse(inputBytes(recording.tc.dir, messagesExpectedFile).toString("utf8")) as MessagesExpectation;
  assert.deepEqual(expected.reference, { client: "anthropic-node", version }, "stale Messages reference SDK; regenerate the direct expectation");
  assert.deepEqual(expected.inputs, recording.inputs, "stale Messages recording/config/request digest; regenerate the direct expectation");
  checkMessagesNativeRequests(expected.nativeRequests, recording.recorded, recording.recorded, true);
  assert.equal(expected.captures.length, recording.requests.length, "one direct SDK capture required per Messages input");
  for (const capture of expected.captures) observeMessagesCapture(capture, recording.fixture.unary, "", recording.model, recording.model);
  return expected;
}
