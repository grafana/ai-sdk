import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { isDeepStrictEqual } from "node:util";
import { Agent } from "undici";
import { z } from "zod";
import { officialStreamValues, openAIResponses } from "./official-profile.mts";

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
    output_tokens: index, output_tokens_details: z.object({ reasoning_tokens: index }),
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
  outputText: z.string(),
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
  assert.ok(isDeepStrictEqual(second.response, first.response), "Responses lifecycle identity changed");
  assert.ok(last.response.id === first.response.id, "Responses terminal changed the response ID");
  assert.ok(last.response.model === first.response.model, "Responses terminal changed the response model");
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
      assert.ok(event.item.id === item.id, "Responses done item changed ID");
      assert.notEqual(event.item.status, "in_progress", "Responses done item is still in progress");
      assert.ok(item.parts.every(part => part.done), "Responses item closed before its content");
      assert.ok(isDeepStrictEqual(event.item.content.map(part => part.text), item.parts.map(part => part.text)), "Responses done item changed assembled text");
      item.done = event.item;
      continue;
    }
    assert.ok(event.item_id === item.id, "Responses content changed item ID");
    if (event.type === "response.content_part.added") {
      assert.equal(event.content_index, item.parts.length, "Responses content must start in index order");
      assert.ok(event.part.text === "", "Responses content did not start empty");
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
        assert.ok(event.text === content.text, "Responses text.done changed assembled text");
        content.textDone = true;
        break;
      case "response.content_part.done":
        assert.ok(content.textDone, "Responses content closed before text.done");
        assert.ok(event.part.text === content.text, "Responses done content changed assembled text");
        content.done = true;
        break;
    }
  }
  assert.equal(items.length, last.response.output.length, "Responses terminal changed the output item count");
  for (const [i, item] of items.entries()) {
    const final: z.infer<typeof message> = last.response.output[i];
    assert.ok(final.id === item.id, "Responses terminal output changed item ID");
    if (item.done) assert.ok(isDeepStrictEqual(item.done, final), "Responses terminal output differs from ordered done items");
    else {
      assert.equal(final.status, "incomplete", "open item must be marked incomplete at the terminal");
      assert.ok(isDeepStrictEqual(final.content.map(part => part.text), item.parts.map(part => part.text)),
        "Responses terminal changed assembled text of an incomplete item");
    }
  }
  const outputText = last.response.output.flatMap(item => item.content.map(part => part.text)).join("");
  return { response: last.response, outputText, snapshots };
}

export function checkIncompleteResponse(value: unknown): IncompleteResponseCapture {
  const result = observation.safeParse(value);
  assert.ok(result.success, "invalid typed Responses SDK observation");
  const capture = result.data;
  const expected = observeEvents(capture.events);
  assert.ok(isDeepStrictEqual(capture.snapshots, expected.snapshots), "Responses SDK interim snapshots differ from accumulated deltas");
  assert.ok(isDeepStrictEqual(capture.response, expected.response), "Responses SDK final response differs from the terminal event");
  assert.ok(capture.outputText === expected.outputText, "Responses SDK output_text differs from assembled output");
  return capture;
}

export function nativeIncompleteResponse(values: readonly unknown[]): IncompleteResponseCapture {
  const events = values.map(value => {
    const result = responseEvent.safeParse(value);
    assert.ok(result.success, "invalid event in native Responses SSE");
    return result.data;
  });
  return { completed: true, events, ...observeEvents(events) };
}

export function rawIncompleteResponse(bytes: Buffer) {
  return nativeIncompleteResponse(officialStreamValues(bytes, openAIResponses.terminal));
}

export function verifyResponsesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("openai/version");
  assert.equal(VERSION, version, "installed OpenAI SDK differs from the Responses reference pin");
}

export async function captureIncompleteResponse({ baseURL, token, request }: { baseURL: string; token: string; request: Record<string, unknown> }, signal: AbortSignal) {
  const loopbackError = "Responses SDK requires a loopback recording or replay endpoint";
  assert.ok(typeof baseURL === "string" && URL.canParse(baseURL) && !/[?#]/.test(baseURL), loopbackError);
  const endpoint = new URL(baseURL);
  assert.ok(endpoint.protocol === "http:" && endpoint.hostname === "127.0.0.1" && endpoint.port && !endpoint.username && !endpoint.password,
    loopbackError);
  assert.ok(typeof token === "string" && token.trim(), "Responses SDK requires a loopback credential");
  assert.ok(!process.env.OPENAI_CUSTOM_HEADERS, "Responses SDK does not accept ambient custom headers");
  const { model, stream: streaming } = request;
  assert.ok(typeof model === "string" && model.trim() && streaming === true, "Responses observer expects a streaming request and model");
  signal.throwIfAborted();

  const { default: OpenAI } = await import("openai");
  const dispatcher = new Agent();
  const path = endpoint.pathname.replace(/\/$/, "") + "/responses";
  try {
    const sdk = new OpenAI({ baseURL: endpoint.href, apiKey: token, maxRetries: 0, organization: null, project: null,
      adminAPIKey: null, webhookSecret: null, logLevel: "off",
      fetch: async (input, init) => {
        const wire = new Request(input, { ...init, redirect: "error" });
        const url = new URL(wire.url);
        assert.ok(url.origin === endpoint.origin && url.pathname === path && !url.search && wire.method === "POST", loopbackError);
        assert.ok(wire.headers.get("authorization") === `Bearer ${token}` && !wire.headers.has("x-api-key"), "unexpected Responses SDK authorization");
        assert.equal(wire.headers.get("content-type"), "application/json", "unexpected Responses SDK content type");
        const options: RequestInit & { dispatcher: Agent } = { dispatcher, headers: {
          authorization: `Bearer ${token}`, "content-type": "application/json", accept: "text/event-stream",
        } };
        const response = await fetch(wire, options);
        assert.ok(response.status === 200 && response.headers.get("content-type")?.split(";", 1)[0].trim().toLowerCase() === "text/event-stream",
          "Responses observer requires an HTTP 200 SSE stream");
        return response;
      },
    });
    const stream = sdk.responses.stream({ ...request, model, stream: true }, { signal });
    const snapshots: IncompleteResponseCapture["snapshots"] = [];
    stream.on("response.output_text.delta", event => snapshots.push(snapshot.parse({ ...event, text: event.snapshot })));
    const events: IncompleteResponseCapture["events"] = [];
    try {
      for await (const event of stream) events.push(responseEvent.parse(event));
      const result = await stream.finalResponse();
      signal.throwIfAborted();
      return { completed: true, events, snapshots, outputText: z.string().parse(result.output_text), response: terminalResponse.parse(result) } as const;
    } finally { stream.abort(); }
  } finally { await dispatcher.destroy(); }
}
