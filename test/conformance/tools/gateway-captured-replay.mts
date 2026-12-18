import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { existsSync, lstatSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { isDeepStrictEqual } from "node:util";
import { stringify } from "yaml";
import type { BetaMessage } from "@anthropic-ai/sdk/resources/beta/messages/messages";
import type { Response } from "openai/resources/responses/responses";
import { loadRecordingCases, screenPublic, type API, type NativeBody, type RecordingCase } from "./inbound-record-case.mts";
import { clientSDK, continueRequest, observeSDK, type Observation } from "./inbound-record-sdk.mts";
import { screenExchange, type NativeExchange } from "./inbound-record-transport.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { nativeProxyEnvironment, startNativeReplayProxy } from "./gateway-native-replay.mts";
import { startCapturedVertexReplay } from "./gateway-vertex-replay.mts";
import { replayHeaderAllowed, replayHTTPResponse } from "./replay-response.mts";
import { replayRequestErrors, replayStreamingErrors, startReplayServer, type ReplayFixture, type ReplaySession } from "./replay.mts";

const knownGaps = new Map([
  ["messages-thinking-tool-loop", 1302], ["messages-prompt-cache-tool-loop", 1305], ["messages-image-input", 1308],
  ["chat-native-tool-loop", 1330], ["responses-encrypted-reasoning-tool-loop", 1348], ["responses-max-output-tokens", 1349],
  ["vertex-messages-thinking-tool-loop", 1302], ["vertex-messages-prompt-cache-tool-loop", 1305],
]);

interface Capture {
  plan: RecordingCase;
  fixture: ReplayFixture;
  requests: NativeExchange["request"][];
  sdk: Observation[];
  knownGap?: number;
}

function expect(actual: unknown, expected: unknown, message: string) {
  assert.ok(isDeepStrictEqual(actual, expected), message);
}

export function loadCapturedInbound(root: string): Capture[] {
  const base = join(root, "testdata", "inbound-captures");
  const plansRoot = join(root, "testdata", "recording-cases");
  if (!existsSync(plansRoot) && !existsSync(base)) return [];
  const suites = readdirSync(plansRoot).filter(file => file.endsWith(".yaml")).map(file => file.slice(0, -5)).sort();
  assert.deepEqual(readdirSync(base).sort(), suites, "capture directories differ from the enrolled plans");
  const cases: Capture[] = [];
  for (const suite of suites) {
    assert.match(suite, /^[a-z0-9][a-z0-9-]*$/);
    const directory = join(base, suite);
    assert.ok(lstatSync(directory).isDirectory());
    const plans = loadRecordingCases(readFileSync(join(plansRoot, suite + ".yaml"), "utf8"));
    assert.deepEqual(readdirSync(directory).sort(), plans.map(c => c.name).sort(), "capture suite inventory differs from its case declarations");
    for (const plan of plans) {
      assert.ok(plan.backend.provider === "anthropic" || plan.backend.provider === "vertex" ||
        (plan.backend.provider === "openai" && plan.mode === "direct"), "unsupported captured replay backend");
      const dir = join(directory, plan.name);
      assert.ok(lstatSync(dir).isDirectory());
      const read = (name: string) => {
        const path = join(dir, name);
        assert.ok(lstatSync(path).isFile());
        return readFileSync(path);
      };
      const metadata = JSON.parse(read("recording.json").toString());
      expect({ api: metadata.api, mode: metadata.mode, backend: metadata.backend, sdk: metadata.sdk },
        { api: plan.api, mode: plan.mode, backend: plan.backend, sdk: clientSDK(plan.api, plan.mode === "direct" && plan.backend.provider === "vertex") },
        `capture identity differs for ${plan.name}`);
      assert.match(metadata.tool.version, /^[a-f0-9]{40}$/);
      const unary = plan.turns[0].request.stream !== true;
      const framing = unary ? "json" : "sse";
      const inputs = plan.turns.map((_, i) => `input-${i + 1}.${framing}`);
      assert.deepEqual(metadata.inputs, inputs);
      expect(readdirSync(dir).sort(), [...inputs, "recording.json", "recorded-requests.jsonl", "recorded-sdk.json"].sort(),
        `unexpected files in capture ${plan.name}`);
      const requests: Capture["requests"] = read("recorded-requests.jsonl").toString().trimEnd().split("\n").map(line => JSON.parse(line));
      const sdk: Capture["sdk"] = JSON.parse(read("recorded-sdk.json").toString());
      for (const turns of [requests, sdk, metadata.http]) assert.equal(turns.length, inputs.length);
      screenPublic({ metadata, sdk });
      const responses = inputs.map((name, i) => {
        const bytes = read(name);
        const http = metadata.http[i];
        assert.equal(http?.status, plan.turns[i].expect?.nativeStatus ?? 200, "capture HTTP status differs from the declared native status");
        const headers = http?.headers;
        assert.ok(headers && typeof headers === "object" && !Array.isArray(headers) &&
          Object.entries(headers).every(([name, value]) => replayHeaderAllowed(name) && typeof value === "string"), "capture HTTP headers are not allowlisted strings");
        const media = unary ? "application/json" : "text/event-stream";
        assert.equal(headers["content-type"]?.split(";", 1)[0]?.trim(), media, "capture HTTP media type differs from its framing");
        replayHTTPResponse(http, unary, "sse", bytes.length);
        screenExchange(plan, { bytes, request: requests[i], framing, http }, plan.turns[i].expect?.streamError ?? false, new Set());
        return bytes;
      });
      cases.push({ plan, fixture: { responses, unary, http: metadata.http }, requests, sdk, knownGap: knownGaps.get(plan.name) });
    }
  }
  assert.equal(new Set(cases.map(c => c.plan.name)).size, cases.length, "duplicate capture case");
  return cases;
}

async function replayCapture(capture: Capture, mode: "direct" | "gateway" | "image-control" | "chat-history-control" | "reasoning-history-control", binaries: string, gateway: string, signal: AbortSignal,
  reference?: Observation[]) {
  const { plan, fixture, requests } = capture;
  const token = `glsa_${randomUUID()}`;
  const key = `backend-${randomUUID()}`;
  const mounted = mode !== "direct";
  const openai = plan.backend.provider === "openai";
  const vertex = plan.backend.provider === "vertex" ? plan.backend : undefined;
  let vertexReplay: Awaited<ReturnType<typeof startCapturedVertexReplay>> | undefined;
  const chatHistoryGap = mounted && capture.knownGap === 1330;
  const reasoningControl = mode === "reasoning-history-control";
  const rejectedLocally = mode === "gateway" && (chatHistoryGap || capture.knownGap === 1308 || plan.turns[0].expect?.nativeStatus === 400);
  const nativeReference = !mounted && plan.mode === "gateway";
  const api = nativeReference ? "messages" : plan.api;
  const replay = await startReplayServer(vertex ? "anthropic" : plan.backend.provider, undefined, ({ headers }) => {
    const bearer = vertex ? vertexReplay?.token : mounted ? key : token;
    assert.ok(mounted && !openai && !vertex ? headers["x-api-key"] === key && !headers.authorization
      : bearer && headers.authorization === `Bearer ${bearer}` && !headers["x-api-key"],
      "unexpected replay credential role");
  });
  let session: ReplaySession;
  const sdk: Observation[] = [];
  const httpHeaders: Record<string, string>[] = [];
  const errorEnvelopes: unknown[] = [];
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  let proxy: Awaited<ReturnType<typeof startNativeReplayProxy>> | undefined;
  try {
    const response = rejectedLocally ? { responses: [], unary: true }
      : mode === "chat-history-control" ? { responses: [Buffer.alloc(0)], unary: true, http: [{ status: 204 }] }
      : reasoningControl ? { ...fixture, responses: fixture.responses.slice(1), http: fixture.http?.slice(1), holdAfter: "response.in_progress" as const }
      : mounted && openai ? { ...fixture, holdAfter: "response.in_progress" as const } : fixture;
    session = replay.activate(plan.name, response, 5_000);
    if (vertex) vertexReplay = await startCapturedVertexReplay(plan, replay.url, mounted, signal);
    if (mounted && openai) proxy = await startNativeReplayProxy("127.0.0.1", { openai: replay.url });
    if (mounted) host = await startPlatformHost({ binaries, gateway, token, key, signal,
      env: proxy ? nativeProxyEnvironment(proxy.url) : vertexReplay?.env, catalog: stringify({
        providers: { replay: vertex ? { type: "vertex", project: vertex.project, location: vertex.location, auth: "service-account", serviceAccountKeyEnv: "VERTEX_SERVICE_ACCOUNT_KEY" }
          : { type: plan.backend.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", ...(!openai ? { baseURL: replay.url } : {}) } },
        models: { "public/conformance": { name: "Conformance", aliases: ["conformance"], primary: {
          provider: "replay", model: plan.backend.model, ...(vertex ? { publisher: "anthropic" } : {}),
        } } },
      }) });
    const endpoint = new URL(host?.namespaceURL ?? replay.url);
    let request: NativeBody = { ...plan.turns[0].request, ...(mounted ? { model: "conformance" } : {}) };
    if (mode === "image-control") {
      request = structuredClone(request);
      let replaced = 0;
      for (const message of request.messages as NativeBody[]) {
        if (Array.isArray(message.content)) message.content = (message.content as NativeBody[]).map(block => {
          if (block.type !== "image") return block;
          replaced++;
          return { type: "text", text: "Image omitted in the text-only control." };
        });
      }
      assert.equal(replaced, 1, "image rejection needs a one-block matched control");
    }
    if (chatHistoryGap) request = continueRequest(request, reference?.[0].result, {
      ...plan.turns[1], ...(mode === "chat-history-control" ? { chatAssistantHistory: "agent" } : {}),
    });
    if (reasoningControl) request = { ...JSON.parse(requests[1].body) as NativeBody, model: "conformance" };
    for (let i = 0; i < (chatHistoryGap || reasoningControl ? 1 : plan.turns.length); i++) {
      if (nativeReference) request = { ...JSON.parse(requests[i].body) as NativeBody, ...(vertex ? { model: vertex.model } : {}) };
      else if (i) request = continueRequest(request, sdk[i - 1].result, plan.turns[i]);
      sdk.push(await observeSDK(api, endpoint.origin, mounted ? endpoint.pathname : "", token, request, signal, {
        firstEvent: () => session.reportClientEvent?.(i + 1),
        vertex: vertexReplay?.vertex,
        responseHeaders: headers => httpHeaders.push(Object.fromEntries([...headers].filter(([name]) => replayHeaderAllowed(name)))),
        errorEnvelope: openai && api === "chat" && mode !== "chat-history-control" ? envelope => errorEnvelopes.push(envelope) : undefined,
      }));
    }
  } finally {
    try { await host?.close(); }
    finally {
      try { await proxy?.stop(); await vertexReplay?.close(); }
      finally { await replay.close(); }
    }
  }
  assert.deepEqual([...replayRequestErrors(session), ...replayStreamingErrors(session), ...replay.stray], []);
  assert.equal(session.requestCount, rejectedLocally ? 0 : mode === "chat-history-control" || reasoningControl ? 1 : requests.length,
    "unexpected native exchange count");
  return { sdk, httpHeaders, errorEnvelopes, requests: session.requests };
}

type Replayed = Awaited<ReturnType<typeof replayCapture>>;

function blocks(value: NativeBody[string]) {
  return typeof value === "string" ? [{ type: "text", text: value }] : value;
}

function messagesRequest(body: NativeBody, gap: number | undefined, reference: boolean): NativeBody {
  const request = structuredClone(body);
  if (gap === 1302 && reference) delete request.thinking;
  if (gap === 1305 && reference && Array.isArray(request.system)) {
    for (const block of request.system as NativeBody[]) delete block.cache_control;
  }
  for (const tool of (request.tools ?? []) as NativeBody[]) {
    if (!reference && tool.eager_input_streaming === true) delete tool.eager_input_streaming;
  }
  for (const message of request.messages as NativeBody[]) {
    let content = blocks(message.content) as NativeBody[];
    if (reference && gap === 1302) content = content.filter(part => part.type !== "thinking");
    for (const part of content) {
      if (part.type === "tool_result") part.content = blocks(part.content);
      if (part.type === "tool_use" && (part.caller as NativeBody | undefined)?.type === "direct") delete part.caller;
    }
    message.content = content;
  }
  return request;
}

function checkNative(capture: Capture, observed: Replayed, mounted: boolean) {
  for (const [i, request] of observed.requests.entries()) {
    const expected = capture.requests[i];
    const description = `native request ${i + 1} differs`;
    assert.equal(request.method, expected.method);
    assert.equal(request.path, expected.path);
    const wire = JSON.parse(expected.body);
    const { authorization: _authorization, "x-api-key": _apiKey, ...headers } = request.headers;
    if (mounted && capture.plan.mode === "direct" && capture.plan.api === "messages") {
      expect(messagesRequest(request.body as NativeBody, capture.knownGap, false), messagesRequest(wire, capture.knownGap, true), description);
      if (capture.plan.backend.provider === "anthropic") {
        expect(headers["anthropic-version"], "2023-06-01", "Gateway must use its native Anthropic API version");
        const beta = expected.headers["anthropic-beta"] ?? (wire.tools?.length ? "structured-outputs-2025-11-13" : undefined);
        expect(headers["anthropic-beta"], beta, "unexpected Anthropic beta header");
        expect(headers["content-type"], expected.headers["content-type"], "native request content type differs");
      } else expect(headers, expected.headers, `protocol headers on ${description}`);
    } else {
      expect(request.body, wire, description);
      expect(headers, expected.headers, `protocol headers on ${description}`);
    }
  }
}

function errorShape(value: unknown) {
  const { request_id: _requestID, error, ...rest } = value as { request_id?: string; error: { message: string; type: string }; type: string };
  const { message, ...detail } = error;
  assert.ok(typeof message === "string" && message.length > 0);
  return { ...rest, error: detail };
}

function verifyLocalRejection(capture: Capture, direct: Replayed, mounted: Replayed) {
  assert.equal(mounted.sdk[0].status, 400, "expected a local HTTP 400 before native I/O");
  const observed = errorShape(mounted.sdk[0].error?.body);
  if (capture.knownGap === 1308) {
    expect(observed, { type: "error", error: { type: "invalid_request_error" } }, "#1308 image rejection changed");
    return;
  }
  expect(observed, errorShape(direct.sdk[0].error?.body), "Gateway HTTP error shape differs from native");
  const stable = (headers: Record<string, string>) => {
    const { "request-id": _requestID, "x-request-id": _gatewayRequestID, "content-type": media, ...rest } = headers;
    return { ...rest, media: media?.split(";", 1)[0] };
  };
  expect(stable(mounted.httpHeaders[0]), stable(direct.httpHeaders[0]), "Gateway error headers differ beyond #1307 exceptions");
}

function messagesOutcome(message: BetaMessage) {
  return {
    text: message.content.flatMap(part => part.type === "text" ? [part.text] : []).join(""),
    tools: message.content.flatMap(part => part.type === "tool_use" ? [{ id: part.id, name: part.name, input: part.input }] : []),
    finish: message.stop_reason,
    usage: [message.usage.input_tokens, message.usage.output_tokens, message.usage.cache_creation_input_tokens ?? 0, message.usage.cache_read_input_tokens ?? 0],
  };
}

export function compareMountedMessage(native: BetaMessage, observed: BetaMessage, gap?: number) {
  const normalized = (message: BetaMessage, reference: boolean) => {
    const shape = structuredClone(message) as unknown as NativeBody;
    if (reference) shape.model = "public/conformance";
    for (const field of ["container", "diagnostics", "stop_details"]) if (shape[field] == null) delete shape[field];
    const content = shape.content as NativeBody[];
    for (const block of content) if (isDeepStrictEqual(block.caller, { type: "direct" })) delete block.caller;
    const usage = shape.usage as NativeBody;
    for (const field of ["cache_creation_input_tokens", "cache_read_input_tokens"]) if (usage[field] === 0) delete usage[field];
    for (const [field, value] of [["service_tier", "standard"], ["inference_geo", "not_available"], ["speed", "standard"]]) {
      if (usage[field] === value) delete usage[field];
    }
    if (isDeepStrictEqual(usage.cache_creation, { ephemeral_5m_input_tokens: 0, ephemeral_1h_input_tokens: 0 })) delete usage.cache_creation;
    if (reference && gap === 1305) delete usage.cache_creation;
    if (reference && gap === 1302) {
      shape.content = content.filter(block => block.type !== "thinking");
      const detail = usage.output_tokens_details as NativeBody | undefined;
      if (detail && Object.keys(detail).length === 1 && typeof detail.thinking_tokens === "number") delete usage.output_tokens_details;
    }
    return shape;
  };
  expect(normalized(observed, false), normalized(native, true), "mounted Messages envelope or ordered content differs from native replay");
}

function compareTranslated(api: API, native: ReturnType<typeof messagesOutcome>, observed: Observation) {
  const result = observed.result;
  assert.ok(result);
  assert.ok(native.finish === "tool_use" || native.finish === "end_turn");
  const [input, output, cacheWrite, cacheRead] = native.usage;
  const totalInput = input + cacheWrite + cacheRead;
  if (api === "chat" && "choices" in result) {
    assert.equal(result.choices.length, 1);
    const [choice] = result.choices;
    const tools = (choice.message.tool_calls ?? []).map(call => {
      assert.equal(call.type, "function");
      return { id: call.id, name: call.function.name, input: JSON.parse(call.function.arguments) };
    });
    expect({ text: choice.message.content ?? "", tools, finish: choice.finish_reason,
      usage: [result.usage?.prompt_tokens, result.usage?.completion_tokens, result.usage?.total_tokens, result.usage?.prompt_tokens_details?.cached_tokens] },
    { text: native.text, tools: native.tools, finish: native.finish === "tool_use" ? "tool_calls" : "stop",
      usage: [totalInput, output, totalInput + output, cacheRead] }, "Chat translation differs from native text, tools, finish or usage");
  } else {
    assert.ok(api === "responses" && "output" in result);
    assert.ok(result.output.every(item => item.type === "message" || item.type === "function_call"));
    const text = result.output.flatMap(item => item.type === "message" ? item.content.flatMap(part => part.type === "output_text" ? [part.text] : []) : []).join("");
    const tools = result.output.flatMap(item => item.type === "function_call" ? [{ id: item.call_id, name: item.name, input: JSON.parse(item.arguments) }] : []);
    expect({ text, tools, status: result.status,
      usage: [result.usage?.input_tokens, result.usage?.output_tokens, result.usage?.total_tokens, result.usage?.input_tokens_details.cached_tokens] },
    { text: native.text, tools: native.tools, status: "completed", usage: [totalInput, output, totalInput + output, cacheRead] },
    "Responses translation differs from native text, tools, finish or usage");
  }
}

function responsesRequest(body: NativeBody, reasoning: boolean, reference: boolean) {
  const request = structuredClone(body);
  if (!reasoning) return request;
  if (typeof request.input === "string") request.input = [{ role: "user", content: request.input }];
  if (reference) {
    request.input = (request.input as NativeBody[]).filter(item => item.type !== "reasoning");
    const effort = request.reasoning as NativeBody;
    assert.equal(effort.summary, undefined);
    effort.summary = "detailed";
  }
  for (const item of request.input as NativeBody[]) {
    if (item.role === "user" && typeof item.content === "string") item.content = [{ type: "input_text", text: item.content }];
    if (reference && item.type === "function_call") {
      delete item.id;
      assert.equal(item.status, "completed");
      delete item.status;
    }
  }
  return request;
}

function responsesOutcome(result: Response, reference: boolean, reasoning: boolean, incomplete: boolean) {
  assert.ok(result.usage, "expected Responses usage");
  return {
    status: result.status,
    incomplete: result.incomplete_details ?? null,
    usage: [result.usage.input_tokens, result.usage.output_tokens, result.usage.total_tokens, result.usage.input_tokens_details.cached_tokens,
      (result.usage.input_tokens_details as unknown as NativeBody).cache_write_tokens, result.usage.output_tokens_details.reasoning_tokens],
    output: result.output.map(item => {
      if (item.type === "reasoning") {
        assert.ok(reasoning, "unexpected reasoning output in output-limited case");
        if (reference) assert.ok(item.encrypted_content, "missing encrypted native reasoning witness");
        else assert.ok(item.encrypted_content == null, "unexpected pass #1348: Gateway preserved encrypted reasoning");
        return { type: item.type, summary: item.summary };
      }
      if (item.type === "function_call") return { type: item.type, id: item.call_id, name: item.name, input: JSON.parse(item.arguments), status: item.status };
      assert.equal(item.type, "message");
      if (incomplete) assert.equal(item.status, reference ? "incomplete" : "completed",
        reference ? "missing incomplete native item witness" : "mounted item-status gap #1349 changed");
      return { type: item.type, role: item.role, status: reference && incomplete ? "completed" : item.status,
        content: item.content.map(part => {
          assert.equal(part.type, "output_text");
          return { type: part.type, text: part.text, annotations: part.annotations, logprobs: part.logprobs ?? [] };
        }) };
    }),
  };
}

function openAIError(replayed: Replayed) {
  const [observed] = replayed.sdk;
  assert.equal(observed.status, 400, "expected a local or native HTTP 400");
  assert.equal(observed.error?.status, 400);
  assert.equal(replayed.errorEnvelopes.length, 1);
  const envelope = replayed.errorEnvelopes[0] as { error?: NativeBody };
  expect(Object.keys(envelope ?? {}), ["error"], "OpenAI error envelope shape differs");
  expect(envelope.error, observed.error?.body, "official SDK error detail differs from the HTTP envelope");
  const { message, ...detail } = envelope.error!;
  assert.ok(typeof message === "string" && message.length > 0);
  return detail;
}

function compareOpenAI(capture: Capture, direct: Replayed, mounted: Replayed) {
  if (capture.plan.api === "chat") {
    expect(openAIError(mounted), { type: "invalid_request_error", code: "invalid_request", param: null }, "Gateway Chat rejection changed");
    if (capture.knownGap === 1330) {
      const original = JSON.parse(capture.requests[1].body);
      assert.ok(original.messages.some((message: NativeBody) => message.role === "assistant" && message.refusal === null), "missing native #1330 continuation witness");
    } else {
      expect(openAIError(direct), { type: "invalid_request_error", code: "empty_array", param: "messages" }, "native Chat error witness changed");
      assert.equal(mounted.httpHeaders[0]["content-type"]?.split(";", 1)[0], direct.httpHeaders[0]["content-type"]?.split(";", 1)[0]);
      const { "content-type": _directMedia, ...nativeHeaders } = direct.httpHeaders[0];
      const { "content-type": _gatewayMedia, ...gatewayHeaders } = mounted.httpHeaders[0];
      assert.ok(Object.keys(nativeHeaders).every(name => name === "x-request-id" || name.startsWith("x-ratelimit-")), "native error gained an unclassified header");
      expect(gatewayHeaders, {}, "Gateway local error headers changed; revisit #1307");
    }
    return;
  }

  const reasoning = capture.knownGap === 1348;
  const incomplete = capture.knownGap === 1349;
  assert.ok(reasoning || incomplete, "missing OpenAI Responses comparison contract");
  for (const [i, turn] of mounted.sdk.entries()) {
    const native = direct.sdk[i].result;
    assert.ok(native && "output" in native && turn.result && "output" in turn.result);
    assert.equal(turn.status, 200);
    assert.equal(turn.result.model, "public/conformance");
    if (incomplete) {
      assert.equal(native.status, "incomplete");
      assert.equal(native.incomplete_details?.reason, "max_output_tokens");
      assert.ok(turn.events.some(event => (event as { type: string }).type === "response.incomplete"), "missing mounted incomplete event");
      const doneStatuses = (sdk: Observation) => sdk.events.flatMap(value => {
        const event = value as { type: string; item?: { type: string; status: string } };
        return event.type === "response.output_item.done" && event.item?.type === "message" ? [event.item.status] : [];
      });
      expect(doneStatuses(direct.sdk[i]), ["incomplete"], "missing native incomplete message-item event");
      expect(doneStatuses(turn), ["completed"], "mounted message-item event gap #1349 changed");
    }
    const request = mounted.requests[i];
    const reference = capture.requests[i];
    assert.equal(request.method, reference.method);
    assert.equal(request.path, reference.path);
    const { authorization: _authorization, ...headers } = request.headers;
    expect(headers, reference.headers, "OpenAI native protocol headers differ");
    const wire: NativeBody = JSON.parse(reference.body);
    if (reasoning && i === 1) {
      const encrypted = (wire.input as NativeBody[]).find(item => item.type === "reasoning")?.encrypted_content;
      const prior = direct.sdk[0].result as Response;
      const item = prior.output.find(item => item.type === "reasoning");
      assert.ok(encrypted && item?.encrypted_content === encrypted, "native turn two must replay the original encrypted content");
      assert.ok(!((request.body as NativeBody).input as NativeBody[]).some(item => item.type === "reasoning"),
        "unexpected pass #1348: mounted turn two sent a reasoning item");
    }
    expect(responsesRequest(request.body as NativeBody, reasoning, false), responsesRequest(wire, reasoning, true), `OpenAI native request ${i + 1} differs`);
    expect(responsesOutcome(turn.result, false, reasoning, incomplete), responsesOutcome(native, true, reasoning, incomplete),
      "mounted Responses output, terminal state or usage differs from native replay");
  }
}

async function verifyCapture(capture: Capture, binaries: string, gateway: string, signal: AbortSignal) {
  const direct = await replayCapture(capture, "direct", binaries, gateway, signal);
  expect(direct.httpHeaders, capture.fixture.http?.map(http => http?.headers), "direct replay HTTP headers differ from the live capture");
  expect(direct.sdk.map(turn => turn.status), capture.fixture.http?.map(http => http?.status), "direct replay HTTP status differs from the live capture");
  if (capture.plan.mode === "direct") {
    checkNative(capture, direct, false);
    expect(direct.sdk, capture.sdk, "direct replay does not reproduce the live SDK evidence");
  }
  const mounted = await replayCapture(capture, "gateway", binaries, gateway, signal, direct.sdk);
  if (capture.plan.backend.provider === "openai") {
    compareOpenAI(capture, direct, mounted);
    if (capture.knownGap === 1330) {
      const control = await replayCapture(capture, "chat-history-control", binaries, gateway, signal, direct.sdk);
      assert.equal(control.requests[0].path, "/v1/responses", "Chat control without null refusal must reach the native backend");
    }
    if (capture.knownGap === 1348) {
      const control = await replayCapture(capture, "reasoning-history-control", binaries, gateway, signal);
      const sent = JSON.parse(control.sdk[0].request.body) as NativeBody;
      const native = JSON.parse(capture.requests[1].body) as NativeBody;
      const reasoning = (request: NativeBody) => (request.input as NativeBody[]).find(item => item.type === "reasoning");
      assert.ok(reasoning(native)?.encrypted_content, "missing captured encrypted history");
      expect(reasoning(sent), reasoning(native), "control did not supply the genuine encrypted reasoning item");
      assert.equal(control.sdk[0].status, 200, "mounted control must accept supplied encrypted history");
      const [request] = control.requests;
      assert.equal(request.path, capture.requests[1].path);
      expect(responsesRequest(request.body as NativeBody, true, false), responsesRequest(native, true, true),
        "supplied encrypted history gap #1348 or native continuation changed");
    }
    return;
  }
  if (capture.knownGap === 1308 || capture.plan.name === "messages-invalid-request-error") {
    verifyLocalRejection(capture, direct, mounted);
    if (capture.knownGap === 1308) {
      assert.ok(direct.sdk[0].status === 200 && direct.sdk[0].result, "native image witness must succeed");
      const control = await replayCapture(capture, "image-control", binaries, gateway, signal);
      assert.ok(control.sdk[0].status === 200 && control.sdk[0].result, "the text-only control must succeed through the Gateway");
      assert.equal(control.requests.length, 1, "the text-only control must reach the backend");
    }
    return;
  }
  checkNative(capture, mounted, true);
  for (const [i, observed] of mounted.sdk.entries()) {
    const native = direct.sdk[i].result;
    assert.ok(native && "content" in native && observed.result && observed.status === 200, "expected a successful replay observation");
    if (capture.plan.api !== "messages") {
      compareTranslated(capture.plan.api, messagesOutcome(native), observed);
      continue;
    }
    assert.ok("content" in observed.result);
    compareMountedMessage(native, observed.result, capture.knownGap);
    if (capture.knownGap === 1302) {
      assert.ok(native.content.some(part => part.type === "thinking" && part.signature), "missing signed native thinking witness");
      assert.ok(!observed.result.content.some(part => part.type === "thinking" || part.type === "redacted_thinking"), "unexpected pass #1302: update the thinking coverage");
    }
    if (capture.knownGap === 1305) {
      assert.ok(i === 0 ? native.usage.cache_creation_input_tokens : native.usage.cache_read_input_tokens, "missing native cache usage witness");
      assert.ok(native.usage.cache_creation && !observed.result.usage.cache_creation, "unexpected pass #1305: update the cache TTL usage coverage");
    }
  }
}

export async function runCapturedInbound(root: string, binaries: string, gateway: string, signal: AbortSignal) {
  const results: { case: string; outcome: "passed" | "expected-failure" | "failed"; issue?: number; error?: string }[] = [];
  for (const capture of loadCapturedInbound(root)) {
    const issue = capture.knownGap;
    try {
      await verifyCapture(capture, binaries, gateway, signal);
      results.push({ case: capture.plan.name, outcome: issue ? "expected-failure" : "passed", ...(issue ? { issue } : {}) });
    } catch (error) { results.push({ case: capture.plan.name, outcome: "failed", error: String(error) }); }
  }
  return results;
}
