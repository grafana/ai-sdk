import assert from "node:assert/strict";
import { join } from "node:path";
import type { IncomingHttpHeaders } from "node:http";
import type { RequestSnapshot } from "./common.mts";
import { fixtureResponse, loadReplayFixture, type ReplayFixture } from "./replay.mts";

type Block = { type: string; text?: string; id?: string; name?: string; input?: unknown };
type Event = { type: string; index?: number; delta?: string };
interface Turn {
  message: { model: string; id: string; role: string; content: Block[]; stopReason: string; usage: number[] };
  events: Event[];
}
interface Capture {
  completed: boolean;
  requests: { method: string; path: string; status: number; credential: string; settings?: unknown }[];
  turns: Turn[];
  failure?: { kind: string; type?: string; message?: string };
  errorTrace?: string;
}

interface MessagesScenario {
  id: string;
  inboundAPI: "anthropic-messages";
  nativeBackend: "anthropic-messages" | "openai-responses";
  provider: "anthropic" | "openai";
  host: "platform-test-host";
  source: "synthetic" | "recorded" | "upstream";
  model: string;
  alias: string;
  prompt: string;
  drivers: readonly ["anthropic-go", "anthropic-node"];
  topology?: never;
  catalog?: never;
  prepareBackend?: never;
  fixture: () => ReplayFixture;
  checkHeaders: (headers: IncomingHttpHeaders, key: string) => void;
  checkRequests: (requests: RequestSnapshot[]) => void;
  checkOutcome: (capture: unknown, prefix: string) => void;
  reference?: { path: string; check: (mounted: unknown, direct: unknown) => void };
}

const canonicalModel = "public/conformance";
const nativeModel = "claude-sonnet-4-5-20250929";
const textPrompt = "hello";
const alias = "messages";
const terminal = [{ type: "message_delta" }, { type: "message_stop" }];
const lookup = "lookup";
const maxTokens = 128;

function assertRequests(capture: Capture, prefix: string, statuses: number[], credential = "bearer") {
  assert.deepEqual(capture.requests.map(({ method, path, status, credential }) => ({ method, path, status, credential })),
    statuses.map(status => ({ method: "POST", path: `${prefix}/v1/messages`, status, credential })), "observed SDK route, status and credential role");
}

function successful(capture: Capture, prefix: string, count = 1) {
  assertRequests(capture, prefix, Array<number>(count).fill(200));
  assert.equal(capture.completed, true, "SDK completed without error");
  assert.equal(capture.failure, undefined, "SDK failure");
  assert.equal(capture.turns.length, count, "SDK message count");
  for (const { message } of capture.turns) {
    assert.equal(message.model, canonicalModel, "canonical catalog model");
    assert.equal(message.role, "assistant", "Messages response role");
    assert.ok(message.id, "Messages response ID");
  }
}

function textTurn(text: string, stopReason: string, usage: number[], turn: Turn) {
  assert.deepEqual(turn.message.content, [{ type: "text", text }], "SDK text blocks");
  assert.equal(turn.message.stopReason, stopReason, "SDK stop reason");
  assert.deepEqual(turn.message.usage, usage, "SDK input, output, cache-read and cache-creation counts");
}

function indexed(type: string, index: number, delta?: string): Event {
  return delta === undefined ? { type, index } : { type, index, delta };
}

function textEvents(chunks: string[]) {
  return [
    { type: "message_start" }, indexed("content_block_start", 0),
    ...chunks.map(text => indexed("content_block_delta", 0, text)), indexed("content_block_stop", 0),
    ...terminal,
  ];
}

function anthropicHeaders(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers["x-api-key"] === key && !headers.authorization, "native request did not use only the Anthropic backend credential");
}

function responsesHeaders(headers: IncomingHttpHeaders, key: string) {
  assert.ok(headers.authorization === `Bearer ${key}` && !headers["x-api-key"], "native request did not use only the Responses backend credential");
}

function nativeRequest(request: RequestSnapshot, model: string, stream: boolean, responses = false) {
  assert.equal(request.method, "POST", "native method");
  assert.equal(request.path, responses ? "/v1/responses" : "/v1/messages", "native path");
  const body = request.body as Record<string, unknown>;
  assert.equal(body.model, model, "resolved native model");
  if (stream) assert.equal(body.stream, true, "native streaming flag");
  else assert.ok(body.stream === false || body.stream === undefined, "native non-streaming flag");
  assert.equal(body[responses ? "max_output_tokens" : "max_tokens"], maxTokens, "native output token limit");
  return body;
}

function userTurn(prompt: string) {
  return { role: "user", content: [{ type: "text", text: prompt }] };
}

function oneAnthropicRequest(requests: RequestSnapshot[], model: string, stream: boolean, prompt: string) {
  assert.equal(requests.length, 1, "native request count");
  const body = nativeRequest(requests[0], model, stream);
  assert.deepEqual(body.messages, [userTurn(prompt)], "translated native prompt");
  return body;
}

function row(scenario: Omit<MessagesScenario, "inboundAPI" | "host" | "drivers" | "alias">): MessagesScenario {
  return { ...scenario, alias, inboundAPI: "anthropic-messages", host: "platform-test-host", drivers: ["anthropic-go", "anthropic-node"] };
}

function textReplay(options: {
  id: string; prompt: string; model: string; source: "upstream" | "recorded";
  directory: string; filename: string; chunks: string[]; usage: number[]; stream: boolean;
}) {
  const { id, prompt, model, source, directory, filename, chunks, usage, stream } = options;
  const relativeDir = `anthropic/${source}/${directory}`;
  const input = `${relativeDir}/${filename}`;
  return row({
    id, prompt, model, source, provider: "anthropic", nativeBackend: "anthropic-messages",
    fixture: () => loadReplayFixture({ name: relativeDir, dir: join(import.meta.dirname, "..", relativeDir), provider: "anthropic" }),
    checkHeaders: anthropicHeaders,
    checkRequests: requests => { oneAnthropicRequest(requests, model, stream, prompt); },
    checkOutcome(raw, prefix) {
      const capture = raw as Capture;
      successful(capture, prefix);
      textTurn(chunks.join(""), "end_turn", usage, capture.turns[0]);
      assert.deepEqual(capture.turns[0].events, stream ? textEvents(chunks) : [], "SDK text event order and terminal event count");
    },
    reference: {
      path: input,
      check(mounted, direct) {
        const observed = direct as Capture;
        assertRequests(observed, "", [200]);
        assert.equal(observed.completed, true, "direct native SDK completion");
        assert.equal(observed.turns.length, 1, "direct native SDK message count");
        const [native] = observed.turns;
        const [gateway] = (mounted as Capture).turns;
        // The imported unary fixture requested Haiku but its native transcript reports Sonnet.
        assert.equal(native.message.model, nativeModel, "model reported by immutable native fixture");
        assert.ok(native.message.id, "native fixture message ID");
        assert.deepEqual(native.events, gateway.events, "direct vs mounted SDK events");
        const comparable = ({ role, content, usage, stopReason }: Turn["message"]) => ({ role, content, usage, stopReason });
        assert.deepEqual(comparable(native.message), comparable(gateway.message), "direct vs mounted SDK semantic outcome");
      },
    },
  });
}

const unary = textReplay({
  id: "messages-unary-text", prompt: "Hello", model: "claude-3-haiku-20240307", source: "upstream",
  directory: "unary-text-generation", filename: "input.response.json", stream: false,
  chunks: ["Hello! I'm doing well, thanks for asking. How are you doing today? Is there anything I can help you with?"],
  usage: [12, 29, 0, 0],
});
const stream = textReplay({
  id: "messages-stream-text", prompt: "Say hello in exactly 3 words.", model: nativeModel, source: "recorded",
  directory: "simple-text", filename: "input.chunks.txt", stream: true, chunks: ["Hello", " to you."], usage: [16, 7, 0, 0],
});

function refusal(id: string, credential: string, status: number) {
  return row({
    id, prompt: textPrompt, model: nativeModel, source: "synthetic", provider: "anthropic", nativeBackend: "anthropic-messages",
    fixture: () => ({ responses: [], unary: true }),
    checkHeaders: anthropicHeaders,
    checkRequests: requests => assert.equal(requests.length, 0, "refusal must not invoke the native backend"),
    checkOutcome(raw, prefix) {
      const capture = raw as Capture;
      assertRequests(capture, prefix, [status], credential);
      assert.equal(capture.completed, false, "SDK must reject the request");
      assert.deepEqual(capture.turns, [], "no success message on refusal");
      if (status === 400) {
        assert.deepEqual(capture.failure, { kind: "api", type: "invalid_request_error", message: "invalid or unsupported request" });
      } else {
        assert.deepEqual(capture.failure, { kind: "api" }, "SDK error for host's plain-text refusal, not an adapter error envelope");
      }
    },
  });
}

const apiKeyOnly = refusal("messages-api-key-only", "x-api-key", 401);
const image = refusal("messages-refused-image", "bearer", 400);

function nativeMessage(id: string, content: unknown[], reason: string | null, input: number, output: number) {
  return { type: "message", id, role: "assistant", model: nativeModel, content, stop_reason: reason, stop_sequence: null,
    usage: { input_tokens: input, output_tokens: output } };
}

function replyEvents(events: object[]) {
  return fixtureResponse(events.map(event => JSON.stringify(event)).join("\n"), "anthropic");
}

function start(id: string, input = 5) {
  return { type: "message_start", message: nativeMessage(id, [], null, input, 0) };
}

function end(reason: string, output = 2) {
  return [
    { type: "message_delta", delta: { stop_reason: reason, stop_sequence: null }, usage: { output_tokens: output } },
    { type: "message_stop" },
  ];
}

function nativeText(text: string) {
  return [
    { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } },
    { type: "content_block_delta", index: 0, delta: { type: "text_delta", text } },
    { type: "content_block_stop", index: 0 },
  ];
}

const calls = [
  { type: "tool_use", name: lookup, id: "toolu_a", input: { city: "Oslo" } },
  { type: "tool_use", name: lookup, id: "toolu_b", input: { city: "Lima" } },
];
const fragments = ['{"city":', '"Oslo"}', '"Lima"}'];
const nativeToolStart = (index: number) => ({ type: "content_block_start", index, content_block: { ...calls[index], input: {} } });
const nativeToolDelta = (index: number, partial_json: string) => ({ type: "content_block_delta", index, delta: { type: "input_json_delta", partial_json } });
const blockStop = (index: number) => ({ type: "content_block_stop", index });
const toolEvents = [
  { type: "message_start" }, indexed("content_block_start", 0), indexed("content_block_start", 1),
  indexed("content_block_delta", 0, fragments[0]), indexed("content_block_delta", 1, fragments[0]),
  indexed("content_block_delta", 0, fragments[1]), indexed("content_block_stop", 0),
  indexed("content_block_delta", 1, fragments[2]), indexed("content_block_stop", 1),
  ...terminal,
];

export const messagesContinuation = row({
  id: "messages-tool-continuation", prompt: textPrompt, model: nativeModel, source: "synthetic", provider: "anthropic", nativeBackend: "anthropic-messages",
  fixture: () => ({ unary: false, responses: [
    replyEvents([
      start("msg_tools"), nativeToolStart(0), nativeToolStart(1),
      nativeToolDelta(0, fragments[0]), nativeToolDelta(1, fragments[0]),
      nativeToolDelta(0, fragments[1]), blockStop(0), nativeToolDelta(1, fragments[2]), blockStop(1),
      ...end("tool_use", 8),
    ]),
    replyEvents([start("msg_done", 10), ...nativeText("received both results"), ...end("end_turn")]),
  ] }),
  checkHeaders: anthropicHeaders,
  checkRequests(requests) {
    assert.equal(requests.length, 2, "tool continuation native request count");
    const first = nativeRequest(requests[0], nativeModel, true);
    const second = nativeRequest(requests[1], nativeModel, true);
    const tools = [{
      name: lookup, eager_input_streaming: true,
      input_schema: { type: "object", properties: { city: { type: "string" } }, required: ["city"] },
    }];
    assert.deepEqual(first.tools, tools, "native tool declaration");
    assert.deepEqual(second.tools, tools, "continuation native tool declaration");
    assert.deepEqual(first.messages, [userTurn(textPrompt)], "first native tool request");
    assert.deepEqual(second.messages, [userTurn(textPrompt), { role: "assistant", content: calls }, {
      role: "user", content: calls.map(({ id }) => ({ type: "tool_result", tool_use_id: id, content: [{ type: "text", text: `result for ${id}` }] })),
    }], "native continuation preserves assistant tool IDs and correlated results");
  },
  checkOutcome(raw, prefix) {
    const capture = raw as Capture;
    successful(capture, prefix, 2);
    const [first, next] = capture.turns;
    assert.deepEqual(first.message.content, calls, "SDK assembled both indexed tools");
    assert.deepEqual(first.events, toolEvents, "SDK interleaved input indexes, closes, and terminal events");
    assert.equal(first.message.stopReason, "tool_use");
    assert.deepEqual(first.message.usage, [5, 8, 0, 0]);
    textTurn("received both results", "end_turn", [10, 2, 0, 0], next);
    assert.deepEqual(next.events, textEvents(["received both results"]));
  },
});

const privateMarker = "synthetic-upstream-error-detail";
const streamFailure = { type: "error", error: { type: "overloaded_error", message: "service unavailable" } };

export function checkMessagesErrorTrace(trace: string) {
  assert.doesNotMatch(trace, new RegExp(privateMarker), "upstream detail leaked in public SSE");
  const frames = trace.trim().split(/\r?\n\r?\n/).map(frame => {
    const name = /^event: (.+)$/m.exec(frame)?.[1];
    const data = /^data: (.+)$/m.exec(frame)?.[1];
    assert.ok(name && data, "expected a complete SSE frame");
    const payload = JSON.parse(data);
    assert.equal(name, payload.type, "SSE event name and JSON discriminator");
    return payload;
  });
  assert.deepEqual(frames.map(frame => frame.type), [
    "message_start", "content_block_start", "content_block_delta", "content_block_stop", "error",
  ], "same exchange must end with one error and no successful terminal event");
  assert.deepEqual(frames.at(-1), streamFailure, "fixed public stream error");
}

const postContentError = row({
  id: "messages-stream-error", prompt: textPrompt, model: nativeModel, source: "synthetic", provider: "anthropic", nativeBackend: "anthropic-messages",
  fixture: () => ({ unary: false, responses: [replyEvents([
    start("msg_partial"), ...nativeText("before the error"),
    { type: "error", error: { type: "overloaded_error", message: privateMarker } },
  ])] }),
  checkHeaders: anthropicHeaders,
  checkRequests: requests => { oneAnthropicRequest(requests, nativeModel, true, textPrompt); },
  checkOutcome(raw, prefix) {
    const capture = raw as Capture;
    assertRequests(capture, prefix, [200]);
    assert.equal(capture.completed, false, "SDK did not complete successfully");
    assert.deepEqual(capture.failure, { kind: "api", ...streamFailure.error }, "SDK consumed the in-stream error");
    assert.equal(capture.turns.length, 1, "SDK partial message count");
    assert.deepEqual(capture.turns[0].message.content, [{ type: "text", text: "before the error" }], "SDK saw text before the error");
    assert.deepEqual(capture.turns[0].events, textEvents(["before the error"]).slice(0, -2), "SDK partial stream lifecycle");
    assert.ok(capture.errorTrace, "capture of the same HTTP response through EOF");
    checkMessagesErrorTrace(capture.errorTrace);
  },
});

function settingRow(crossBackend: boolean) {
  const model = crossBackend ? "gpt-4.1" : nativeModel;
  const provider = crossBackend ? "openai" : "anthropic";
  const reply = crossBackend ? {
    id: "resp_settings", object: "response", model, status: "completed",
    output: [{ id: "msg_settings", type: "message", role: "assistant", status: "completed", content: [{ type: "output_text", text: "settings response", annotations: [] }] }],
    usage: { input_tokens: 5, output_tokens: 2, total_tokens: 7 },
  } : nativeMessage("msg_settings", [{ type: "text", text: "settings response" }], "end_turn", 5, 2);
  return row({
    id: crossBackend ? "messages-responses-settings" : "messages-settings", prompt: textPrompt, model, source: "synthetic", provider,
    nativeBackend: crossBackend ? "openai-responses" : "anthropic-messages",
    fixture: () => ({ unary: true, responses: [Buffer.from(JSON.stringify(reply))] }),
    checkHeaders: crossBackend ? responsesHeaders : anthropicHeaders,
    checkRequests(requests) {
      assert.equal(requests.length, 1, "settings native request count");
      const body = nativeRequest(requests[0], model, false, crossBackend);
      assert.doesNotMatch(JSON.stringify(body), /"(?:thinking|cache_control)"\s*:/, "accepted thinking and cache controls are not applied");
      if (crossBackend) {
        assert.equal(body.parallel_tool_calls, false, "Anthropic disabled flag inverts on Responses");
        assert.equal(body.store, false, "storage disabled");
        assert.equal(body.output_config, undefined, "no Anthropic output options on Responses");
        assert.equal((body.reasoning as { effort?: string } | undefined)?.effort, undefined, "inbound effort is ignored on Responses");
        assert.deepEqual(body.input, [
          { role: "system", content: "guide" },
          { role: "user", content: [{ type: "input_text", text: textPrompt }] },
        ], "translated Responses input");
        assert.ok(Array.isArray(body.tools) && body.tools.length === 1 && body.tools[0].name === lookup, "translated Responses tool declaration");
      } else {
        assert.deepEqual(body.tool_choice, { type: "auto", disable_parallel_tool_use: true }, "parallel tool option applied on Anthropic");
        assert.deepEqual(body.output_config, { effort: "high" }, "effort applied on Anthropic");
        assert.deepEqual(body.messages, [userTurn(textPrompt)], "translated native prompt");
        assert.deepEqual(body.system, [{ type: "text", text: "guide" }], "applied Anthropic system text");
        assert.deepEqual(body.tools, [{ name: lookup, input_schema: { type: "object", properties: {} } }], "applied Anthropic tool declaration");
      }
    },
    checkOutcome(raw, prefix) {
      const capture = raw as Capture;
      successful(capture, prefix);
      assert.deepEqual(capture.requests[0].settings, [true, true, true, true, true, true], "SDK actually sent thinking, three cache controls, parallel flag and effort");
      textTurn("settings response", "end_turn", [5, 2, 0, 0], capture.turns[0]);
    },
  });
}

export const messagesScenarios = [unary, stream, apiKeyOnly, image, messagesContinuation, postContentError, settingRow(false), settingRow(true)];
