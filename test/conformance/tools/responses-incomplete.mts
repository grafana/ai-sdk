import assert from "node:assert/strict";
import { lstatSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { join } from "node:path";
import type OpenAI from "openai";
import { z } from "zod";
import { parseConfig, parseRequestSnapshots, type RequestSnapshot } from "./common.mts";
import { acquisitionFiles, acquisitionRequestFile, officialProfileRoot, officialStreamValues, openAIResponses,
  readAcquisition, responsesSelector } from "./official-profile.mts";
import { replayRequestErrors, startReplayServer } from "./replay.mts";

export const responsesConfig = Object.freeze({
  model: "gpt-4.1-mini",
  prompt: "Write a numbered list of 100 different colors, one color per line. Do not summarize or stop early.",
  maxRetries: 0,
});
const outputBudget = 16;
const inputFile = "input.sse";
const client = "openai-node";

export function responsesDirectory(root: string) {
  const inbound = officialProfileRoot(root);
  const paths = [join(root, "testdata"), inbound, join(inbound, "openai"), join(inbound, "openai", "recorded"), join(inbound, responsesSelector)];
  for (const path of paths) assert.ok(lstatSync(path).isDirectory(), "Responses acquisition path must use regular directories");
  return paths[paths.length - 1];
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

const index = z.number().int().nonnegative();
const id = z.string().min(1);
const part = z.object({ type: z.literal("output_text"), text: z.string() });
const message = z.object({ type: z.literal("message"), id, role: z.literal("assistant"), status: z.enum(["in_progress", "completed", "incomplete"]), content: z.array(part) });
const responseIdentity = z.object({ id, object: z.literal("response"), model: z.string().min(1) });
const startResponse = responseIdentity.extend({ status: z.literal("in_progress"), output: z.tuple([]) });
const terminalResponse = responseIdentity.extend({
  status: z.literal("incomplete"),
  incomplete_details: z.object({ reason: z.literal("max_output_tokens") }),
  error: z.null().optional(),
  usage: z.object({
    input_tokens: index, input_tokens_details: z.object({ cached_tokens: index }),
    output_tokens: index.max(outputBudget), output_tokens_details: z.object({ reasoning_tokens: index }),
    total_tokens: index,
  }),
  output: z.array(message),
});
const seq = { sequence_number: index };
const itemIndex = { ...seq, output_index: index };
const partIndex = { ...itemIndex, item_id: id, content_index: index };
const responseEvent = z.discriminatedUnion("type", [
  z.object({ ...seq, type: z.literal("response.created"), response: startResponse }),
  z.object({ ...seq, type: z.literal("response.in_progress"), response: startResponse }),
  z.object({ ...seq, type: z.literal("response.incomplete"), response: terminalResponse }),
  z.object({ ...itemIndex, type: z.literal("response.output_item.added"), item: message }),
  z.object({ ...itemIndex, type: z.literal("response.output_item.done"), item: message }),
  z.object({ ...partIndex, type: z.literal("response.content_part.added"), part }),
  z.object({ ...partIndex, type: z.literal("response.content_part.done"), part }),
  z.object({ ...partIndex, type: z.literal("response.output_text.delta"), delta: z.string().min(1) }),
  z.object({ ...partIndex, type: z.literal("response.output_text.done"), text: z.string() }),
]);
const snapshot = z.object({ ...partIndex, text: z.string() });
const observation = z.object({
  completed: z.literal(true),
  response: terminalResponse,
  events: z.array(responseEvent),
  snapshots: z.array(snapshot),
});

export type IncompleteResponseCapture = z.infer<typeof observation>;

function observeEvents(events: IncompleteResponseCapture["events"]) {
  const first = events[0];
  const second = events[1];
  const last = events.at(-1);
  assert.ok(first?.type === "response.created" && second?.type === "response.in_progress" && last?.type === "response.incomplete",
    "Responses stream requires created, in_progress, then an incomplete terminal");
  assert.deepEqual(second.response, first.response, "Responses lifecycle identity changed");
  assert.equal(last.response.id, first.response.id, "Responses terminal changed the response ID");
  assert.equal(last.response.model, first.response.model, "Responses terminal changed the response model");
  const { input_tokens, input_tokens_details, output_tokens, output_tokens_details, total_tokens } = last.response.usage;
  assert.equal(total_tokens, input_tokens + output_tokens, "Responses usage total does not match input plus output");
  assert.ok(input_tokens_details.cached_tokens <= input_tokens && output_tokens_details.reasoning_tokens <= output_tokens,
    "Responses token details exceed their totals");

  const items: { id: string; parts: { text: string; textDone: boolean; done: boolean }[]; done?: z.infer<typeof message> }[] = [];
  const snapshots: IncompleteResponseCapture["snapshots"] = [];
  let previous = -1;
  for (const [position, event] of events.entries()) {
    assert.ok(event.sequence_number > previous, "Responses sequence numbers must increase");
    previous = event.sequence_number;
    if (!("output_index" in event)) {
      assert.ok(position === 0 || position === 1 || position === events.length - 1, "unexpected Responses lifecycle event");
      continue;
    }
    if (event.type === "response.output_item.added") {
      assert.equal(event.output_index, items.length, "Responses items must start in output order");
      assert.ok(event.item.status === "in_progress" && event.item.content.length === 0, "Responses item did not start empty");
      assert.ok(!items.some(item => item.id === event.item.id), "duplicate Responses item ID");
      items.push({ id: event.item.id, parts: [] });
      continue;
    }
    const item = items[event.output_index];
    assert.ok(item && !item.done, "Responses event requires an open output item");
    if (event.type === "response.output_item.done") {
      assert.equal(event.item.id, item.id, "Responses done item changed ID");
      assert.notEqual(event.item.status, "in_progress", "Responses done item is still in progress");
      assert.ok(item.parts.every(part => part.done), "Responses item closed before its content");
      assert.deepEqual(event.item.content.map(part => part.text), item.parts.map(part => part.text), "Responses done item changed assembled text");
      item.done = event.item;
      continue;
    }
    assert.equal(event.item_id, item.id, "Responses content changed item ID");
    if (event.type === "response.content_part.added") {
      assert.equal(event.content_index, item.parts.length, "Responses content must start in index order");
      assert.equal(event.part.text, "", "Responses content did not start empty");
      item.parts.push({ text: "", textDone: false, done: false });
      continue;
    }
    const content = item.parts[event.content_index];
    assert.ok(content && !content.done, "Responses event requires open content");
    switch (event.type) {
      case "response.output_text.delta":
        assert.ok(!content.textDone, "Responses text delta after text.done");
        content.text += event.delta;
        snapshots.push(snapshot.parse({ ...event, text: content.text }));
        break;
      case "response.output_text.done":
        assert.ok(!content.textDone, "duplicate Responses text.done");
        assert.equal(event.text, content.text, "Responses text.done changed assembled text");
        content.textDone = true;
        break;
      case "response.content_part.done":
        assert.ok(content.textDone, "Responses content closed before text.done");
        assert.equal(event.part.text, content.text, "Responses done content changed assembled text");
        content.done = true;
        break;
    }
  }
  assert.deepEqual(items.map(item => item.done), last.response.output, "Responses terminal output differs from ordered done items");
  return { response: last.response, snapshots };
}

export function checkIncompleteResponse(value: unknown): IncompleteResponseCapture {
  const capture = observation.parse(value);
  const expected = observeEvents(capture.events);
  assert.deepEqual(capture.snapshots, expected.snapshots, "Responses SDK interim snapshots differ from accumulated deltas");
  assert.deepEqual(capture.response, expected.response, "Responses SDK final response differs from the terminal event");
  return capture;
}

export function rawIncompleteResponse(bytes: Buffer): IncompleteResponseCapture {
  const events = officialStreamValues(bytes, openAIResponses.terminal).map(value => responseEvent.parse(value));
  const projected = observeEvents(events);
  const model = projected.response.model;
  assert.ok(model === responsesConfig.model || (model.startsWith(`${responsesConfig.model}-`) && /^\d{4}-\d{2}-\d{2}$/.test(model.slice(responsesConfig.model.length + 1))),
    "native Responses model does not match the approved model");
  return { completed: true, events, ...projected };
}

export function verifyResponsesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("openai/version");
  assert.equal(VERSION, version, "installed OpenAI SDK differs from the Responses reference pin");
}

export async function captureIncompleteResponse({ baseURL, token, request }: { baseURL: string; token: string; request: Record<string, unknown> }, signal: AbortSignal) {
  const { default: OpenAI } = await import("openai");
  const sdk = new OpenAI({ baseURL, apiKey: token, maxRetries: 0, organization: null, project: null,
    adminAPIKey: null, webhookSecret: null, logLevel: "off",
    fetch: (input, init) => fetch(input, { ...init, redirect: "error" }),
  });
  const { model, stream: streaming } = request;
  assert.ok(typeof model === "string" && streaming === true, "Responses observer expects a streaming request and model");
  const stream = sdk.responses.stream({ ...request, model, stream: true }, { signal });
  const snapshots: IncompleteResponseCapture["snapshots"] = [];
  stream.on("response.output_text.delta", event => snapshots.push(snapshot.parse({ ...event, text: event.snapshot })));
  const events: IncompleteResponseCapture["events"] = [];
  for await (const event of stream) events.push(responseEvent.parse(event));
  return { completed: true, events, snapshots, response: terminalResponse.parse(await stream.finalResponse()) } as const;
}

function expectedResponsesRequest(credential: string): RequestSnapshot {
  return { method: "POST", path: openAIResponses.path, headers: { authorization: credential, "content-type": "application/json" }, body: responsesRequest() };
}

export function loadResponsesCase(root: string, version: string) {
  const dir = responsesDirectory(root);
  assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", inputFile, ...acquisitionFiles].sort(), "expected one complete Responses acquisition");
  const { bytes, inputs, model, observedSDK } = readAcquisition(dir, version, [inputFile], { protocol: openAIResponses, client });
  assert.deepEqual(parseConfig(bytes["config.yaml"].toString("utf8"), "Responses acquisition config"), responsesConfig, "unexpected Responses acquisition config");
  assert.equal(model, responsesConfig.model, "unexpected Responses acquisition model");
  assert.deepEqual(parseRequestSnapshots(bytes[acquisitionRequestFile].toString("utf8")), [expectedResponsesRequest("<redacted>")],
    "Responses acquisition native request differs from the approved profile");
  const raw = rawIncompleteResponse(bytes[inputFile]);
  assert.deepEqual(checkIncompleteResponse(observedSDK), raw, "recorded Responses SDK observation differs from native SSE");
  return { fixture: { unary: false, responses: [bytes[inputFile]] }, observedSDK: raw, inputs, version };
}

export async function replayResponsesCase(recording: ReturnType<typeof loadResponsesCase>) {
  verifyResponsesReferenceVersion(recording.version);
  const token = "responses-direct-replay-token";
  const server = await startReplayServer(openAIResponses.provider, undefined, request => {
    assert.equal(request.headers.authorization, `Bearer ${token}`, "unexpected direct replay credential role");
    assert.equal(request.headers["x-api-key"], undefined, "unexpected alternate direct replay credential");
  });
  try {
    const session = server.activate(responsesSelector, recording.fixture);
    const capture = checkIncompleteResponse(await captureIncompleteResponse({ baseURL: `${server.url}/v1`, token, request: responsesRequest() }, AbortSignal.timeout(10_000)));
    server.deactivate();
    assert.deepEqual(replayRequestErrors(session), []);
    const requests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
    assert.deepEqual(requests, [expectedResponsesRequest("<redacted>")]);
    assert.deepEqual(server.stray, []);
    assert.deepEqual(capture, recording.observedSDK, "direct Responses replay differs from the acquired SDK observation");
    return capture;
  } finally { await server.close(); }
}
