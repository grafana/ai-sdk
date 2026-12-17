import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { existsSync, lstatSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { isDeepStrictEqual } from "node:util";
import { stringify } from "yaml";
import type { BetaMessage } from "@anthropic-ai/sdk/resources/beta/messages/messages";
import { loadRecordingCases, screenPublic, type API, type NativeBody, type RecordingCase } from "./inbound-record-case.mts";
import { clientSDK, continueRequest, observeSDK, type Observation } from "./inbound-record-sdk.mts";
import { screenExchange, type NativeExchange } from "./inbound-record-transport.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { replayHeaderAllowed, replayHTTPResponse } from "./replay-response.mts";
import { replayRequestErrors, replayStreamingErrors, startReplayServer, type ReplayFixture, type ReplaySession } from "./replay.mts";

const knownGaps = new Map([
  ["messages-thinking-tool-loop", 1302], ["messages-prompt-cache-tool-loop", 1305], ["messages-image-input", 1308],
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
      assert.equal(plan.backend.provider, "anthropic", "captured replay currently mounts Anthropic backends");
      const dir = join(directory, plan.name);
      assert.ok(lstatSync(dir).isDirectory());
      const read = (name: string) => {
        const path = join(dir, name);
        assert.ok(lstatSync(path).isFile());
        return readFileSync(path);
      };
      const metadata = JSON.parse(read("recording.json").toString());
      expect({ api: metadata.api, mode: metadata.mode, backend: metadata.backend, sdk: metadata.sdk },
        { api: plan.api, mode: plan.mode, backend: plan.backend, sdk: clientSDK(plan.api) }, `capture identity differs for ${plan.name}`);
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

async function replayCapture(capture: Capture, mode: "direct" | "gateway" | "image-control", binaries: string, gateway: string, signal: AbortSignal) {
  const { plan, fixture, requests } = capture;
  const token = `glsa_${randomUUID()}`;
  const key = `backend-${randomUUID()}`;
  const mounted = mode !== "direct";
  const rejectedLocally = mode === "gateway" && (capture.knownGap === 1308 || plan.name === "messages-invalid-request-error");
  const nativeReference = !mounted && plan.mode === "gateway";
  const api = nativeReference ? "messages" : plan.api;
  const replay = await startReplayServer(plan.backend.provider, undefined, ({ headers }) => {
    assert.ok(mounted ? headers["x-api-key"] === key && !headers.authorization : headers.authorization === `Bearer ${token}` && !headers["x-api-key"],
      "unexpected replay credential role");
  });
  let session: ReplaySession;
  const sdk: Observation[] = [];
  const httpHeaders: Record<string, string>[] = [];
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  try {
    session = replay.activate(plan.name, rejectedLocally ? { responses: [], unary: true } : fixture, 5_000);
    if (mounted) host = await startPlatformHost({ binaries, gateway, token, key, signal, catalog: stringify({
      providers: { replay: { type: plan.backend.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url } },
      models: { "public/conformance": { name: "Conformance", aliases: ["conformance"], primary: { provider: "replay", model: plan.backend.model } } },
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
    for (let i = 0; i < plan.turns.length; i++) {
      if (nativeReference) request = JSON.parse(requests[i].body);
      else if (i) request = continueRequest(request, sdk[i - 1].result, plan.turns[i]);
      sdk.push(await observeSDK(api, endpoint.origin, mounted ? endpoint.pathname : "", token, request, signal, {
        firstEvent: () => session.reportClientEvent?.(i + 1),
        responseHeaders: headers => httpHeaders.push(Object.fromEntries([...headers].filter(([name]) => replayHeaderAllowed(name)))),
      }));
    }
  } finally {
    try { await host?.close(); }
    finally { await replay.close(); }
  }
  assert.deepEqual([...replayRequestErrors(session), ...replayStreamingErrors(session), ...replay.stray], []);
  assert.equal(session.requestCount, rejectedLocally ? 0 : requests.length, "unexpected native exchange count");
  return { sdk, httpHeaders, requests: session.requests };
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
    if (mounted && capture.plan.mode === "direct") {
      expect(messagesRequest(request.body as NativeBody, capture.knownGap, false), messagesRequest(wire, capture.knownGap, true), description);
      expect(request.headers["anthropic-version"], "2023-06-01", "Gateway must use its native Anthropic API version");
      const beta = expected.headers["anthropic-beta"] ?? (wire.tools?.length ? "structured-outputs-2025-11-13" : undefined);
      expect(request.headers["anthropic-beta"], beta, "unexpected Anthropic beta header");
      expect(request.headers["content-type"], expected.headers["content-type"], "native request content type differs");
    } else {
      expect(request.body, wire, description);
      const { authorization: _authorization, "x-api-key": _apiKey, ...headers } = request.headers;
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

async function verifyCapture(capture: Capture, binaries: string, gateway: string, signal: AbortSignal) {
  const direct = await replayCapture(capture, "direct", binaries, gateway, signal);
  expect(direct.httpHeaders, capture.fixture.http?.map(http => http?.headers), "direct replay HTTP headers differ from the live capture");
  expect(direct.sdk.map(turn => turn.status), capture.fixture.http?.map(http => http?.status), "direct replay HTTP status differs from the live capture");
  if (capture.plan.mode === "direct") {
    checkNative(capture, direct, false);
    expect(direct.sdk, capture.sdk, "direct replay does not reproduce the live SDK evidence");
  }
  const mounted = await replayCapture(capture, "gateway", binaries, gateway, signal);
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
