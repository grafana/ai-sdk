import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type IncomingHttpHeaders } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, describe, it } from "node:test";
import { generateText } from "ai";
import { createGateway } from "@ai-sdk/gateway";
import type { LanguageModelV4CallOptions } from "@ai-sdk/provider";
import { buildGoClientCapture, captureGoClient } from "./go-client-capture";
import { comprehensiveGoldenCase, fileInputGoldenCase, routingGatewayOptions } from "./request-cases";
import { assertValidRequest } from "./schema";

let directory: string;
let binary: string;
before(() => {
  directory = mkdtempSync(join(tmpdir(), "wp7-go-differential-"));
  binary = buildGoClientCapture(directory, process.env.GRAFANA_CLIENT_MUTATION_SOURCE);
});
after(() => { rmSync(directory, { recursive: true, force: true }); });

async function collect<T>(stream: ReadableStream<T>): Promise<T[]> {
  const parts: T[] = [];
  for await (const part of stream) parts.push(part);
  return parts;
}

const unary = {
  content: [{ type: "text", text: "hello" }, { type: "text", text: "" }],
  finishReason: { unified: "stop", raw: "end_turn" },
  usage: { inputTokens: { total: 2, noCache: 2, cacheRead: 0, cacheWrite: 0 }, outputTokens: { total: 1, text: 1, reasoning: 0 }, raw: { input_tokens: 2, service_tier: "standard" } },
  request: { body: "ignored" }, response: { modelId: "ignored", id: "ignored" }, warnings: [{ type: "other", message: "ignored" }],
};

type Captured = { method: string; path: string; headers: IncomingHttpHeaders; body: unknown };
async function endpoint(body: string, status = 200, contentType = "application/json") {
  const requests: Captured[] = [];
  const server = createServer(async (request, response) => {
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    const raw = Buffer.concat(chunks).toString();
    requests.push({ method: request.method!, path: request.url!, headers: request.headers, body: raw === "" ? null : JSON.parse(raw) });
    response.writeHead(status, { "content-type": contentType, "x-public-response": "value" }); response.end(body);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address(); assert.ok(address && typeof address !== "string");
  const baseURL = `http://127.0.0.1:${address.port}/api/v1/aisdk`;
  return { baseURL, requests, stop: () => new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve())) };
}

async function truncatedUnaryEndpoint() {
  let requests = 0;
  const partialBody = '{"private":"sensitive-value"';
  const server = createServer((request, response) => {
    request.resume();
    requests++;
    response.writeHead(200, { "content-type": "application/json", "content-length": "4096" });
    response.flushHeaders();
    response.write(partialBody, () => response.socket?.destroy());
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address(); assert.ok(address && typeof address !== "string");
  return {
    baseURL: `http://127.0.0.1:${address.port}/api/v1/aisdk`,
    requests: () => requests,
    stop: () => new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve())),
  };
}

function semanticRequest(request: Captured) {
  if (request.method === "POST") assertValidRequest(request.body, "Go/TypeScript differential request");
  const names = ["x-access-token", "x-grafana-id", "x-configured", "x-call", "ai-language-model-id", "ai-language-model-specification-version", "ai-language-model-streaming", "content-type"];
  return { method: request.method, path: request.path, body: request.body, headers: Object.fromEntries(names.filter((name) => request.headers[name] !== undefined).map((name) => [name, request.headers[name]])) };
}

function goOptions(options: LanguageModelV4CallOptions): unknown {
  return JSON.parse(JSON.stringify(options, (_key, value: unknown) => value instanceof Uint8Array ? Buffer.from(value).toString("base64") : value));
}

async function cancellationEndpoint(streaming: boolean) {
  let requests = 0;
  let closed = 0;
  const server = createServer(async (request, response) => {
    for await (const _chunk of request) { /* consume request before observing cancellation */ }
    requests++;
    response.once("close", () => { closed++; });
    if (streaming) {
      response.writeHead(200, { "content-type": "text/event-stream" });
      response.write('data: {"type":"text-start","id":"first"}\n\n');
    }
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address(); assert.ok(address && typeof address !== "string");
  return {
    baseURL: `http://127.0.0.1:${address.port}/api/v1/aisdk`,
    requests: () => requests,
    closed: () => closed,
    stop: async () => { server.closeAllConnections(); await new Promise<void>((resolve) => server.close(() => resolve())); },
  };
}

function hasAbortCause(error: any): boolean {
  for (let current = error, depth = 0; current != null && depth < 10; current = current.cause, depth++) {
    if (current.name === "AbortError") return true;
  }
  return false;
}

async function eventually(check: () => boolean, label: string): Promise<void> {
  const deadline = Date.now() + 3_000;
  while (!check()) {
    assert.ok(Date.now() < deadline, label);
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
}

describe("Go and exact-pinned Gateway differential", () => {
  it("covers every protected header with lower, upper, and canonical casing in both call modes", async () => {
    const authenticationNames = ["authorization", "x-access-token", "x-grafana-id"];
    const protectedNames = [...authenticationNames, "content-type", "accept", "ai-language-model-id", "ai-language-model-specification-version", "ai-language-model-streaming"];
    const casings = [(name: string) => name, (name: string) => name.toUpperCase(), (name: string) => name.split("-").map((part) => part[0]!.toUpperCase() + part.slice(1)).join("-")];
    let classifiedOwnershipDifferences = 0;
    for (const streaming of [false, true]) {
      for (const header of protectedNames) for (const casing of casings) {
        const key = casing(header);
        const server = await endpoint(streaming ? 'data: {"type":"text-start","id":"a"}\n\n' : JSON.stringify(unary), 200, streaming ? "text/event-stream" : "application/json");
        try {
          const headers = { [key]: "call-injection", "x-custom": "call", "x-empty": "" };
          const options = { prompt: [], headers };
          const tsModel = createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token", "x-custom": "configured", [key]: "configured-injection" } })("assistant");
          const ts = streaming ? await tsModel.doStream(options) : await tsModel.doGenerate(options);
          if ("stream" in ts) for await (const _part of ts.stream) { /* drain the actual pinned client */ }
          const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", headers: { [key]: ["configured-injection"], "x-custom": ["configured"] }, options });
          if (authenticationNames.includes(header)) {
            assert.equal(go.error?.message, "grafana: reserved authentication header");
            assert.equal(server.requests.length, 1, "Go rejects reserved authentication headers before network activity");
            classifiedOwnershipDifferences++;
            continue;
          }
          assert.equal(go.error, undefined);
          const actual = server.requests[1]!;
          const expected: Record<string, string> = { "x-access-token": "token", "content-type": "application/json", accept: streaming ? "text/event-stream" : "application/json", "ai-language-model-id": "assistant", "ai-language-model-specification-version": "4", "ai-language-model-streaming": String(streaming) };
          for (const name of protectedNames) assert.equal(actual.headers[name], expected[name], `${key}: ${name} must have one client-owned value`);
          assert.equal(actual.headers["x-custom"], "call");
          assert.equal(actual.headers["x-empty"], "");
          assert.deepEqual((actual.body as any).headers, headers);
          assert.deepEqual((ts.request?.body as any).headers, headers);
          assert.deepEqual((streaming ? go.request : go.result.request).body.headers, headers);
          if (server.requests[0]!.headers[header] !== actual.headers[header]) classifiedOwnershipDifferences++;
          assertValidRequest(actual.body, "protected header request");
        } finally { await server.stop(); }
      }
    }
    assert.ok(classifiedOwnershipDifferences > 0, "pinned permissive header overrides differ intentionally from protected Go ownership");
  });

  it("preserves retryability for a post-header unary transport failure", async () => {
    const server = await truncatedUnaryEndpoint();
    try {
      let ts: any;
      try { await createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant").doGenerate({ prompt: [] }); } catch (error) { ts = error; }
      assert.ok(ts, "pinned client must observe a failed body read");
      assert.equal(ts.statusCode, 200, "pinned client must observe a post-header failure");
      assert.equal(ts.isRetryable, true, "pinned client must classify the socket failure as retryable");
      assert.equal(server.requests(), 1);

      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options: { prompt: [] } });
      assert.equal(go.result, undefined);
      assert.equal(go.error?.statusCode, 200);
      assert.equal(go.error?.isRetryable, ts.isRetryable);
      assert.equal(go.error?.canceled, false);
      assert.ok(go.error.causes.some((cause: string) => cause.includes("unexpected EOF")), "Go must retain the body-read cause");
      assert.ok(!go.error.message.includes("sensitive-value"), "public error must not expose the body");
      assert.equal(server.requests(), 2, "neither client replays the request");
    } finally { await server.stop(); }
  });

  it("preserves cancellation before I/O, during unary reads, and after the first stream part", async () => {
    for (const streaming of [false, true]) {
      const server = await cancellationEndpoint(streaming);
      try {
        const client = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const options = { prompt: [], abortSignal: AbortSignal.abort() };
        await assert.rejects(Promise.resolve(streaming ? client.doStream(options) : client.doGenerate(options)), hasAbortCause);
        const before = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] }, abortBefore: true });
        assert.equal(before.error?.canceled, true);
        assert.equal(server.requests(), 0);
        if (!streaming) {
          const controller = new AbortController();
          const pending = client.doGenerate({ prompt: [], abortSignal: controller.signal });
          await eventually(() => server.requests() === 1, "TypeScript unary entered transport");
          controller.abort();
          await assert.rejects(Promise.resolve(pending), hasAbortCause);
          const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options: { prompt: [] }, cancelAfterMs: 100 });
          assert.equal(go.error?.canceled, true);
        } else {
          const controller = new AbortController();
          const result = await client.doStream({ prompt: [], abortSignal: controller.signal });
          const reader = result.stream.getReader();
          const first = await reader.read();
          controller.abort();
          await assert.rejects(reader.read(), hasAbortCause);
          const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options: { prompt: [] }, abortAfterParts: 1 });
          assert.deepEqual(go.parts, [first.value]);
          assert.equal(go.canceled, true);
        }
        await eventually(() => server.closed() === 2, "both canceled transports close");
        assert.equal(server.requests(), 2, "cancellation must never trigger retries");
      } finally { await server.stop(); }
    }
  });

  it("projects the existing comprehensive pinned request golden with explicit Go presence gaps", async () => {
    const captured = (await comprehensiveGoldenCase.capture())[0]!;
    const original = captured.body as Record<string, any>;
    const expected = structuredClone(original);
    const assistant = expected.prompt.find((message: any) => message.role === "assistant");
    delete assistant.content.find((part: any) => part.type === "tool-call").providerExecuted;
    const tool = expected.prompt.find((message: any) => message.role === "tool");
    delete tool.content.find((part: any) => part.type === "tool-approval-response").reason;
    delete expected.responseFormat.description;
    delete expected.tools[0].description;
    const server = await endpoint(JSON.stringify(unary));
    try {
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options: original });
      assert.equal(go.error, undefined);
      assertValidRequest(server.requests[0]!.body, "Go comprehensive golden projection");
      assert.deepEqual(server.requests[0]!.body, expected);
    } finally { await server.stop(); }
  });

  it("matches every focused registered-client file input in both call modes", async () => {
    const pinned = await fileInputGoldenCase.capture();
    assert.deepEqual(pinned.map((request) => request.streaming), [false, true]);
    for (const request of pinned) {
      const server = await endpoint(request.streaming
        ? 'data: {"type":"stream-start","warnings":[]}\n\ndata: {"type":"finish","finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}\n\n'
        : JSON.stringify(unary), 200, request.streaming ? "text/event-stream" : "application/json");
      try {
        const go = await captureGoClient(binary, {
          baseURL: server.baseURL,
          accessToken: "access-token",
          modelID: "grafana/files",
          mode: request.streaming ? "stream" : "generate",
          options: request.body,
        });
        assert.equal(go.error, undefined);
        assert.equal(server.requests.length, 1);
        assertValidRequest(server.requests[0]!.body, "Go file input projection");
        assert.deepEqual(server.requests[0]!.body, request.body);
        assert.equal(server.requests[0]!.headers["ai-language-model-streaming"], String(request.streaming));
        assert.equal(server.requests[0]!.headers["ai-language-model-id"], "grafana/files");
      } finally { await server.stop(); }
    }
  });

  const cases: Array<{ name: string; options: LanguageModelV4CallOptions }> = [
    { name: "text", options: { prompt: [{ role: "user", content: [{ type: "text", text: "hello" }] }] } },
    { name: "scalar and collection presence", options: { prompt: [{ role: "system", content: "" }, { role: "user", content: [{ type: "text", text: "" }] }], maxOutputTokens: 0, temperature: 0, topP: 0, topK: 0, presencePenalty: 0, frequencyPenalty: 0, seed: 0, stopSequences: [], tools: [], responseFormat: { type: "text" }, headers: { "x-call": "" }, providerOptions: { opaque: { nested: [null, false, 0, "", [], {}] }, empty: {} } } },
    { name: "file bytes URL reference and text", options: { prompt: [{ role: "user", content: [
      { type: "file", mediaType: "application/octet-stream", data: { type: "data", data: new Uint8Array([0, 1, 2]) } },
      { type: "file", mediaType: "text/plain", data: { type: "url", url: new URL("https://example.com/%") } },
      { type: "file", mediaType: "application/pdf", data: { type: "reference", reference: { provider: "file-1" } } },
      { type: "file", mediaType: "text/plain", data: { type: "text", text: "" } },
    ] }] } },
    { name: "tools schema and opaque options", options: { prompt: [{ role: "tool", content: [{ type: "tool-result", toolCallId: "call-1", toolName: "lookup", output: { type: "json", value: { ok: false } } }, { type: "tool-approval-response", approvalId: "approve-1", approved: false }] }], tools: [{ type: "function", name: "lookup", inputSchema: { type: "object", properties: {} }, strict: false, inputExamples: [] }], toolChoice: { type: "tool", toolName: "lookup" }, responseFormat: { type: "json", schema: { type: "object" }, name: "answer" }, reasoning: "high" } },
  ];
  for (const testCase of cases) it(`matches ${testCase.name} requests and unary normalization`, async () => {
    const server = await endpoint(JSON.stringify(unary));
    try {
      const configured = { "x-access-token": "access-token", "x-configured": "configured" };
      const client = createGateway({ apiKey: "test-key", baseURL: server.baseURL, headers: configured });
      const requestOptions = testCase.name.includes("file") ? testCase.options : structuredClone(testCase.options);
      const input = goOptions(requestOptions);
      const ts = await client("assistant").doGenerate(requestOptions);
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "access-token", modelID: "assistant", mode: "generate", headers: { "x-configured": ["configured"] }, options: input, preferBytes: testCase.name.includes("file") });
      assert.equal(go.error, undefined);
      assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
      assert.deepEqual(go.result.content.map((part: { type: string; text?: string }) => ({ type: part.type, text: part.text ?? "" })), ts.content);
      assert.deepEqual(go.result.finishReason, ts.finishReason); assert.deepEqual(go.result.usage, ts.usage);
      assert.deepEqual(go.result.request, JSON.parse(JSON.stringify(ts.request))); assert.equal(go.result.response.modelId, undefined); assert.equal(go.result.response.id, undefined);
      assert.deepEqual(ts.warnings, unary.warnings); assert.deepEqual(go.result.warnings, ts.warnings);
    } finally { await server.stop(); }
  });

  for (const [name, gateway] of [
    ["routing and request-account controls", routingGatewayOptions],
    ["explicit empty only", { only: [] }],
  ] as const) {
    for (const streaming of [false, true]) it(`matches typed GatewayOptions with pinned GatewayProviderOptions for ${name} (streaming=${streaming})`, async () => {
      const body = streaming ? 'data: {"type":"stream-start","warnings":[]}\n\ndata: [DONE]\n\n' : JSON.stringify(unary);
      const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "route" }] }], providerOptions: { gateway: structuredClone(gateway), anthropic: { sendReasoning: false } } };
        const model = createGateway({ apiKey: "test-key", baseURL: server.baseURL, headers: { "x-access-token": "access-token" } })("grafana/assistant");
        if (streaming) { for await (const _part of (await model.doStream(options)).stream) { /* drain */ } } else await model.doGenerate(options);
        const go = await captureGoClient(binary, {
          baseURL: server.baseURL, accessToken: "access-token", modelID: "grafana/assistant", mode: streaming ? "stream" : "generate",
          options: { prompt: options.prompt, providerOptions: { anthropic: { sendReasoning: false } } }, gatewayOptions: gateway,
        });
        assert.equal(go.error, undefined);
        assert.equal(server.requests.length, 2);
        assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
        assert.deepEqual((server.requests[1]!.body as { providerOptions: unknown }).providerOptions, { gateway, anthropic: { sendReasoning: false } });
      } finally { await server.stop(); }
    });
  }

  it("decodes relevant variant fields without rejecting unrelated fields", async () => {
    const tools = [
      { type: "tool-call", toolCallId: "call", toolName: "echo", input: "{}", providerExecuted: true, dynamic: false, result: false, preliminary: {}, isError: [] },
      { type: "tool-result", toolCallId: "call", toolName: "echo", result: false, dynamic: false, preliminary: false, isError: false, input: {}, providerExecuted: "ignored" },
      { type: "tool-call", toolCallId: "null-call", toolName: "echo", input: "{}", dynamic: null, providerExecuted: null },
      { type: "tool-result", toolCallId: "null-call", toolName: "echo", result: 0, dynamic: null, preliminary: null, isError: null },
    ];
    const project = (part: any) => {
      switch (part.type) {
        case "text": return { type: part.type, text: part.text };
        case "text-delta": return { type: part.type, id: part.id, delta: part.delta };
        case "tool-call": return { type: part.type, toolCallId: part.toolCallId, toolName: part.toolName, input: part.input, providerExecuted: part.providerExecuted ?? false, dynamic: part.dynamic ?? null };
        case "tool-result": return { type: part.type, toolCallId: part.toolCallId, toolName: part.toolName, result: part.result, isError: part.isError ?? false, preliminary: part.preliminary ?? null, dynamic: part.dynamic ?? null };
        default: throw new Error(`unexpected part ${part.type}`);
      }
    };
    for (const streaming of [false, true]) {
      const text = streaming ? { type: "text-delta", id: "text", delta: "hello" } : { type: "text", text: "hello" };
      const values = [{ ...text, dynamic: {}, providerExecuted: "ignored", result: [], toolName: false }, ...tools];
      const payload = streaming ? values.map(value => `data: ${JSON.stringify(value)}\n\n`).join("") : JSON.stringify({ ...unary, content: values });
      const server = await endpoint(payload, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const parts: unknown[] = [];
        if (streaming) {
          for await (const part of (await model.doStream({ prompt: [] })).stream) parts.push(part);
        } else {
          parts.push(...(await model.doGenerate({ prompt: [] })).content);
        }
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
        assert.equal(go.error, undefined);
        const got = streaming ? go.parts : go.result.content;
        assert.deepEqual(got.map(project), parts.map(project));
        assert.equal(got[1].dynamic, false);
        assert.equal(got[2].dynamic, false);
        assert.equal(got[2].preliminary, false);
      } finally { await server.stop(); }
    }
  });

  for (const streaming of [false, true]) it(`projects only the selected warning, source and file arms (streaming=${streaming})`, async () => {
    const warnings = [
      { type: "unsupported", feature: "temperature", details: "ignored for this model", message: {}, setting: null },
      { type: "compatibility", feature: "seed", setting: [] },
      { type: "deprecated", setting: "maxTokens", message: "use maxOutputTokens", details: 42, feature: [] },
      { type: "other", message: "notice", feature: false },
    ];
    const content = [
      { type: "source", sourceType: "url", id: "u", url: "https://example.com", title: "web", filename: 42, mediaType: {} },
      { type: "source", sourceType: "document", id: "d", title: "doc", filename: "f.txt", mediaType: "text/plain", url: false },
      { type: "file", mediaType: "text/plain", data: { type: "data", data: "YWJj", url: "opaque:inactive", originalUrl: 42 } },
      { type: "reasoning-file", mediaType: "text/plain", data: { type: "url", url: "opaque:url", originalUrl: "", data: {} } },
    ];
    const start = { type: "stream-start", warnings, providerMetadata: false, id: {} };
    const body = streaming ? [start, ...content].map(part => `data: ${JSON.stringify(part)}\n\n`).join("") : JSON.stringify({ ...unary, warnings, content });
    const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
    try {
      const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
      const ts = streaming ? await collect((await model.doStream({ prompt: [] })).stream) : await model.doGenerate({ prompt: [] });
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      const tsWarnings = Array.isArray(ts) ? (ts[0] as typeof start).warnings : ts.warnings;
      const tsContent = Array.isArray(ts) ? ts.slice(1) : ts.content;
      assert.deepEqual(tsWarnings, warnings, "pinned client passes through inactive members");
      assert.deepEqual(tsContent, content);
      const gotWarnings = streaming ? go.parts[0].warnings : go.result.warnings;
      const gotContent = streaming ? go.parts.slice(1) : go.result.content;
      assert.deepEqual(gotWarnings, [
        { type: "unsupported", feature: "temperature", details: "ignored for this model" },
        { type: "compatibility", feature: "seed" },
        { type: "deprecated", setting: "maxTokens", message: "use maxOutputTokens" },
        { type: "other", message: "notice" },
      ]);
      for (const [i, fields] of [[0, { sourceType: "url", id: "u", url: "https://example.com", title: "web" }], [1, { sourceType: "document", id: "d", title: "doc", filename: "f.txt", mediaType: "text/plain" }]] as const) {
        assert.equal(gotContent[i].type, "source");
        const { type: _type, text: _legacyTitle, ...source } = gotContent[i];
        assert.deepEqual(source, fields);
      }
      assert.deepEqual(gotContent.slice(2), [
        { type: "file", mediaType: "text/plain", data: { type: "data", data: "YWJj" } },
        { type: "reasoning-file", mediaType: "text/plain", data: { type: "url", url: "opaque:url", originalUrl: "" } },
      ]);
      assert.equal(server.requests.length, 2);
    } finally { await server.stop(); }
  });

  for (const streaming of [false, true]) it(`uses ordinary Go typed member matching without renaming opaque keys (streaming=${streaming})`, async () => {
    const part = streaming
      ? '{"type":"future-first","Type":"text-delta","ID":"t","delta":"first","DELTA":"second","ProviderMetadata":{"OddCase":{"X":1}}}'
      : '{"type":"future-first","Type":"text","text":"first","TEXT":"second","ProviderMetadata":{"OddCase":{"X":1}}}';
    const finish = { FinishReason: { Unified: "stop" }, Usage: { InputTokens: { TOTAL: 0 }, OutputTokens: {}, Raw: { X: 1 } } };
    const finishEvent = { Type: "finish", ...finish };
    const body = streaming ? `data: ${part}\n\ndata: ${JSON.stringify(finishEvent)}\n\n` : JSON.stringify({ Content: [JSON.parse(part)], ...finish });
    const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
    try {
      const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
      if (streaming) {
        const ts = await collect((await model.doStream({ prompt: [] })).stream);
        assert.deepEqual(ts, [JSON.parse(part), finishEvent]);
      } else {
        const ts = await model.doGenerate({ prompt: [] });
        assert.equal(ts.content, undefined, "pinned JavaScript does not match property names case-insensitively");
        assert.deepEqual(ts.response?.body, JSON.parse(body));
      }
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      const got = streaming ? go.parts[0] : go.result.content[0];
      assert.deepEqual(got, streaming
        ? { type: "text-delta", id: "t", delta: "second", providerMetadata: { OddCase: { X: 1 } } }
        : { type: "text", text: "second", providerMetadata: { OddCase: { X: 1 } } });
      const end = streaming ? go.parts[1] : go.result;
      assert.deepEqual(end.finishReason, { unified: "stop" });
      assert.deepEqual(end.usage, { inputTokens: { total: 0 }, outputTokens: {}, raw: { X: 1 } });
      assert.equal(server.requests.length, 2);
    } finally { await server.stop(); }
  });

  const invalidSelectedResponses = [
    { name: "missing required text or delta", content: { type: "text", other: "safe" }, event: { type: "text-delta", id: "t", other: "safe" } },
    { name: "null selected metadata", content: { type: "custom", kind: "new.marker", providerMetadata: null }, event: { type: "custom", kind: "new.marker", providerMetadata: null } },
    { name: "unknown content or stream arm", content: { type: "unknown-future" }, event: { type: "unknown-future" } },
    { name: "malformed selected source field", content: { type: "source", sourceType: "url", id: "u", url: {}, filename: 42 }, event: { type: "source", sourceType: "url", id: "u", url: {}, filename: 42 } },
    { name: "unrepresentable selected file arm", content: { type: "file", mediaType: "text/plain", data: { type: "reference", reference: {} } }, event: { type: "file", mediaType: "text/plain", data: { type: "reference", reference: {} } } },
    { name: "malformed selected warning field", overrides: { warnings: [{ type: "other", message: {}, feature: "ignored" }] }, event: { type: "stream-start", warnings: [{ type: "other", message: {}, feature: "ignored" }] } },
    { name: "invalid required usage count", overrides: { usage: { inputTokens: { total: null }, outputTokens: {} } }, event: { type: "finish", finishReason: unary.finishReason, usage: { inputTokens: { total: null }, outputTokens: {} } } },
    { name: "unknown unified finish", overrides: { finishReason: { unified: "new-finish" } }, event: { type: "finish", finishReason: { unified: "new-finish" }, usage: unary.usage } },
  ];
  for (const { name, content, event, overrides } of invalidSelectedResponses) it(`fails explicitly for ${name} rather than silently dropping it`, async () => {
    const later = { type: "text-delta", id: "t", delta: "after" };
    const document = { ...unary, ...(content ? { content: [content] } : {}), ...overrides };
    for (const streaming of [false, true]) {
      const body = streaming ? `data: ${JSON.stringify(event)}\n\ndata: ${JSON.stringify(later)}\n\n` : JSON.stringify(document);
      const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
        if (streaming) {
          assert.deepEqual(await collect((await model.doStream({ prompt: [] })).stream), [event, later], "pinned TS passes the event through");
          assert.equal(go.error, undefined);
          assert.deepEqual(go.parts, [{ type: "error", error: { message: "grafana: invalid stream event", statusCode: 200, isRetryable: false } }]);
        } else {
          const ts = await model.doGenerate({ prompt: [] });
          assert.deepEqual(ts.response?.body, document);
          assert.equal(go.result, undefined);
          assert.deepEqual(go.error?.apiError, { message: "grafana: invalid unary result", statusCode: 200, isRetryable: false });
        }
        assert.equal(server.requests.length, 2);
      } finally { await server.stop(); }
    }
  });

  const duplicateFields = [
    { name: "null discriminator", part: '"type":"text","type":null,"text":"ok"', event: '"type":"text-delta","Type":null,"id":"t","delta":"ok"' },
    { name: "wrong-type duplicate before a valid value", part: '"type":"text","text":{},"text":"ok"', event: '"type":"text-delta","id":"t","delta":{},"delta":"ok"' },
    { name: "null tool flags", part: '"type":"tool-call","toolCallId":"cid","toolName":"tool","input":"{}","providerExecuted":true,"providerExecuted":null', event: '"type":"tool-input-start","id":"cid","toolName":"tool","providerExecuted":true,"providerExecuted":null', accepted: true },
    { name: "null result error flag", part: '"type":"tool-result","toolCallId":"cid","toolName":"tool","result":false,"isError":true,"isError":null', event: '"type":"tool-result","toolCallId":"cid","toolName":"tool","result":false,"isError":true,"isError":null', accepted: true },
  ];
  for (const { name, part, event, accepted } of duplicateFields) it(`uses Go typed duplicate handling for ${name}`, async () => {
    for (const streaming of [false, true]) {
      const content = `{${part}}`;
      const frame = `{${event}}`;
      const later = { type: "text-delta", id: "after", delta: "after" };
      const body = streaming ? `data: ${frame}\n\ndata: ${JSON.stringify(later)}\n\n` : `{"content":[${content}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{},"outputTokens":{}}}`;
      const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
        if (streaming) {
          assert.deepEqual(await collect((await model.doStream({ prompt: [] })).stream), [JSON.parse(frame), later]);
        } else {
          assert.deepEqual((await model.doGenerate({ prompt: [] })).content, [JSON.parse(content)]);
        }
        if (accepted) {
          assert.equal(go.error, undefined);
          const expected = JSON.parse(streaming ? frame : content);
          delete expected.providerExecuted;
          delete expected.isError;
          assert.deepEqual(streaming ? go.parts : go.result.content, streaming ? [expected, later] : [expected]);
        } else if (streaming) {
          assert.deepEqual(go.parts, [{ type: "error", error: { message: "grafana: invalid stream event", statusCode: 200, isRetryable: false } }]);
        } else {
          assert.equal(go.result, undefined);
          assert.deepEqual(go.error?.apiError, { message: "grafana: invalid unary result", statusCode: 200, isRetryable: false });
        }
        assert.equal(server.requests.length, 2);
      } finally { await server.stop(); }
    }
  });

  it("merges repeated typed usage groups without merging opaque raw values", async () => {
    const payload = '"finishReason":{"unified":"stop"},"usage":{"inputTokens":{"total":0},"raw":{"discarded":true}},"usage":{"outputTokens":{},"raw":{"retained":true}}';
    for (const streaming of [false, true]) {
      const event = `{"type":"finish",${payload}}`;
      const body = streaming ? `data: ${event}\n\n` : `{"content":[],${payload}}`;
      const server = await endpoint(body, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
        const ts = streaming ? (await collect((await model.doStream({ prompt: [] })).stream))[0] : await model.doGenerate({ prompt: [] });
        assert.deepEqual(ts && "usage" in ts && ts.usage, { outputTokens: {}, raw: { retained: true } });
        assert.equal(go.error, undefined);
        assert.deepEqual((streaming ? go.parts[0] : go.result).usage, { inputTokens: { total: 0 }, outputTokens: {}, raw: { retained: true } });
        assert.equal(server.requests.length, 2);
      } finally { await server.stop(); }
    }
  });

  it("matches custom unary content and stream events for known and unknown kinds", async () => {
    const custom = [
      { type: "custom", kind: "openai.compaction", providerMetadata: { openai: { type: "compaction", itemId: "cmp_1", encryptedContent: "ENC", nested: { none: null, no: false, zero: 0, empty: "" } } } },
      { type: "custom", kind: "anthropic.fallback", providerMetadata: { anthropic: { type: "fallback", from: { model: "a" }, to: { model: "b" } } } },
      { type: "custom", kind: "example.future_block" },
      { type: "custom", kind: "example.empty", providerMetadata: {} },
    ];
    const project = (part: any, emptyMetadataIsAbsent = false) => part.type === "custom"
      ? { type: part.type, kind: part.kind, metadata: part.providerMetadata === undefined || (emptyMetadataIsAbsent && Object.keys(part.providerMetadata).length === 0) ? "absent" : JSON.stringify(part.providerMetadata) }
      : { type: part.type, id: part.id, text: part.text, delta: part.delta };
    for (const streaming of [false, true]) {
      const values = streaming
        ? [{ type: "stream-start", warnings: [] }, custom[0], { type: "text-start", id: "t" }, { type: "text-delta", id: "t", delta: "hi" }, custom[1], { type: "text-end", id: "t" }, custom[2], custom[3],
          { type: "finish", finishReason: { unified: "stop" }, usage: { inputTokens: {}, outputTokens: {} } }]
        : [{ type: "text", text: "hi" }, ...custom];
      const payload = streaming ? values.map(value => `data: ${JSON.stringify(value)}\n\n`).join("") : JSON.stringify({ ...unary, content: values });
      const server = await endpoint(payload, 200, streaming ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const tsParts: any[] = [];
        if (streaming) {
          for await (const part of (await model.doStream({ prompt: [] })).stream) tsParts.push(part);
        } else {
          tsParts.push(...(await model.doGenerate({ prompt: [] })).content);
        }
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
        assert.equal(go.error, undefined);
        const goParts: any[] = streaming ? go.parts : go.result.content;
        const isContent = (part: any) => part.type === "custom" || part.type === "text" || part.type === "text-start" || part.type === "text-delta" || part.type === "text-end";
        const expected = tsParts.filter(isContent).map((part) => project(part));
        assert.deepEqual(goParts.filter(isContent).map((part) => project(part, true)), tsParts.filter(isContent).map((part) => project(part, true)));
        assert.equal(expected.find((part) => part.kind === "example.empty")?.metadata, "{}");
        assert.deepEqual(expected.filter((part) => part.type === "custom").map((part) => part.kind), ["openai.compaction", "anthropic.fallback", "example.future_block", "example.empty"]);
      } finally { await server.stop(); }
    }
  });

  it("matches provider definitions, continuation and hosted unary output", async () => {
    const serverBody = { content: [
      { type: "tool-call", toolCallId: "call", toolName: "echo", input: "{}", providerExecuted: true, dynamic: true, providerMetadata: { anthropic: { caller: { type: "direct" } } } },
      { type: "tool-result", toolCallId: "call", toolName: "echo", result: { value: 0 }, isError: true, providerMetadata: { anthropic: { caller: { type: "direct" } } } },
    ], finishReason: { unified: "tool-calls" }, usage: { inputTokens: {}, outputTokens: {} } };
    const server = await endpoint(JSON.stringify(serverBody));
    try {
      const options: LanguageModelV4CallOptions = {
        prompt: [{ role: "assistant", content: [
          { type: "tool-call", toolCallId: "history", toolName: "echo", input: {}, providerExecuted: true, providerOptions: { anthropic: { caller: { type: "direct" } } } },
          { type: "tool-result", toolCallId: "history", toolName: "echo", output: { type: "json", value: { ok: true } }, providerOptions: { anthropic: { caller: { type: "direct" } } } },
        ] }],
        tools: [{ type: "provider", id: "anthropic.code_execution_20260120", name: "code", args: {} }],
      };
      const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token" } })("assistant").doGenerate(options);
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options });
      assert.equal(go.error, undefined);
      assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
      assert.deepEqual(go.result.content, ts.content);
      assert.deepEqual(go.result.finishReason, ts.finishReason);
      assert.deepEqual(go.result.usage, ts.usage);
      assert.deepEqual(go.result.request, JSON.parse(JSON.stringify(ts.request)));
    } finally { await server.stop(); }
  });

  it("keeps provider-defined client tools separate from hosted execution", async () => {
    const body = { content: [{ type: "tool-call", toolCallId: "computer", toolName: "browser", input: "{}" }], finishReason: { unified: "tool-calls" }, usage: { inputTokens: {}, outputTokens: {} } };
    const server = await endpoint(JSON.stringify(body));
    try {
      const options: LanguageModelV4CallOptions = { prompt: [], tools: [{ type: "provider", id: "openai.computer", name: "browser", args: {} }] };
      const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token" } })("assistant").doGenerate(options);
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options });
      assert.equal(go.error, undefined);
      assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
      assert.deepEqual(go.result.content, ts.content);
      const tsCall = ts.content[0];
      assert.equal(tsCall.type, "tool-call");
      if (tsCall.type === "tool-call") assert.notEqual(tsCall.providerExecuted, true);
      assert.notEqual(go.result.content[0].providerExecuted, true);
    } finally { await server.stop(); }
  });

  it("matches hosted stream markers, preliminary results and result-only continuation", async () => {
    const events = [
      { type: "tool-input-start", id: "call", toolName: "echo", providerExecuted: true, dynamic: false },
      { type: "tool-input-delta", id: "call", delta: "" },
      { type: "tool-input-end", id: "call" },
      { type: "tool-call", toolCallId: "call", toolName: "echo", input: "{}", providerExecuted: true, dynamic: true, providerMetadata: { anthropic: { caller: { type: "direct" } } } },
      { type: "tool-result", toolCallId: "call", toolName: "echo", result: "preview", preliminary: true, providerMetadata: { anthropic: { caller: { type: "direct" } } } },
      { type: "tool-result", toolCallId: "call", toolName: "echo", result: "done", isError: false },
      { type: "finish", finishReason: { unified: "stop" }, usage: { inputTokens: {}, outputTokens: {} } },
    ];
    const server = await endpoint(events.map((event) => `data: ${JSON.stringify(event)}\n\n`).join(""), 200, "text/event-stream");
    try {
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "assistant", content: [{ type: "tool-call", toolCallId: "previous", toolName: "echo", input: {}, providerExecuted: true }] }] };
      const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token" } })("assistant").doStream(options);
      const parts: unknown[] = []; for await (const part of ts.stream) parts.push(part);
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options });
      assert.equal(go.error, undefined);
      const normalize = (part: any) => {
        if (part.type === "tool-result" && part.isError === false) {
          const { isError: _disabled, ...rest } = part;
          return rest;
        }
        return part;
      };
      assert.deepEqual(go.parts.map(normalize), parts.map(normalize));
      assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
    } finally { await server.stop(); }
  });

  it("matches public discovery and alias order", async () => {
    const models = [{ id: "assistant", name: "Assistant", description: null, specification: { specificationVersion: "v4", provider: "grafana", modelId: "assistant" } }, { id: "grafana/assistant", name: "Alias", specification: { specificationVersion: "v4", provider: "grafana", modelId: "grafana/assistant" } }];
    const server = await endpoint(JSON.stringify({ models, private: "ignored" }));
    try {
      const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token" } }).getAvailableModels();
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", mode: "discovery" });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.models.map((model: any) => ({ ...model, description: model.description ?? null })), ts.models.map((model) => ({ ...model, description: model.description ?? null })));
      assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
    } finally { await server.stop(); }
  });

  it("matches stream order, raw filtering, timestamps, DONE and EOF", async () => {
    const values = [{ type: "stream-start", warnings: [] }, { type: "response-metadata", id: "response-1", modelId: "assistant", timestamp: "2026-08-22T00:00:00.123Z" }, { type: "text-start", id: "a" }, { type: "text-delta", id: "a", delta: "" }, { type: "raw", rawValue: { x: 1 } }, { type: "text-delta", id: "a", delta: "hello" }, { type: "text-end", id: "a" }, { type: "finish", finishReason: { unified: "stop" }, usage: { inputTokens: {}, outputTokens: {}, raw: { input_tokens: 2, service_tier: "standard" } } }];
    for (const includeRawChunks of [false, true]) {
      const server = await endpoint(values.map((value) => `data: ${JSON.stringify(value)}\r\n\r\n`).join("") + "data: [DONE]\r\n\r\n", 200, "text/event-stream");
      try {
        const options: LanguageModelV4CallOptions = { prompt: [], ...(includeRawChunks ? { includeRawChunks: true } : {}) };
        const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL, headers: { "x-access-token": "token" } })("assistant").doStream(options);
        const parts: unknown[] = []; for await (const part of ts.stream) parts.push(part);
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options });
        assert.equal(go.error, undefined);
        const normalize = (part: any) => ({ ...part, ...(part.type === "stream-start" ? { warnings: part.warnings ?? [] } : {}), ...(part.timestamp ? { timestamp: new Date(part.timestamp).toISOString() } : {}) });
        assert.deepEqual(go.parts.map(normalize), parts.map(normalize));
        assert.deepEqual(semanticRequest(server.requests[1]!), semanticRequest(server.requests[0]!));
      } finally { await server.stop(); }
    }
  });

  it("matches non-terminal public errors, bare-CR framing, and EOF without finish", async () => {
    const values = [{ type: "text-start", id: "a" }, { type: "error", error: { message: "safe failure", type: "internal_server_error", code: "upstream_error", param: null, statusCode: 502, retryable: true } }, { type: "text-delta", id: "a", delta: "after error" }];
    for (const delimiter of ["\n", "\r\n", "\r"]) {
      const wire = "\ufeff" + values.map((value) => `event: message${delimiter}id: ignored${delimiter}data: ${JSON.stringify(value)}${delimiter}${delimiter}`).join("") + `data: {"type":"text-end","id":"ignored-unterminated"}`;
      const server = await endpoint(wire, 200, "text/event-stream");
      try {
        const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant").doStream({ prompt: [] });
        const parts: unknown[] = []; for await (const part of ts.stream) parts.push(part);
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options: { prompt: [] } });
        assert.equal(go.error, undefined);
        const normalize = (part: any) => part.type === "error" ? { type: part.type, message: part.error.message, statusCode: part.error.statusCode, retryable: part.error.isRetryable ?? part.error.retryable } : part;
        assert.deepEqual(go.parts.map(normalize), parts.map(normalize));
        assert.deepEqual(go.parts.map((part: any) => part.type), ["text-start", "error", "text-delta"]);
      } finally { await server.stop(); }
    }
  });

  it("matches status-less provider errors, value-less raw parts, and EOF after a final error", async () => {
    const statusLess = { type: "error", error: { message: "provider stream error", type: "internal_server_error", param: null, code: "provider_error", retryable: false } };
    const values = [{ type: "text-start", id: "a" }, { type: "raw" }, statusLess, { type: "text-delta", id: "a", delta: "after error" }, { type: "raw" }, statusLess];
    for (const includeRawChunks of [false, true]) {
      const server = await endpoint(values.map((value) => `data: ${JSON.stringify(value)}\n\n`).join(""), 200, "text/event-stream");
      try {
        const options: LanguageModelV4CallOptions = { prompt: [], ...(includeRawChunks ? { includeRawChunks: true } : {}) };
        const ts = await createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant").doStream(options);
        const parts: unknown[] = []; for await (const part of ts.stream) parts.push(part);
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options });
        assert.equal(go.error, undefined);
        const normalize = (part: any) => part.type === "error" ? { type: part.type, message: part.error.message, statusCode: part.error.statusCode || undefined, retryable: part.error.isRetryable ?? part.error.retryable } : part;
        assert.deepEqual(go.parts.map(normalize), parts.map(normalize));
        const types = includeRawChunks ? ["text-start", "raw", "error", "text-delta", "raw", "error"] : ["text-start", "error", "text-delta", "error"];
        assert.deepEqual(go.parts.map((part: any) => part.type), types);
        for (const part of go.parts.filter((part: any) => part.type === "error") as any[]) {
          assert.deepEqual(normalize(part), { type: "error", message: "provider stream error", statusCode: undefined, retryable: false });
        }
      } finally { await server.stop(); }
    }
  });

  for (const [name, param] of [["omitted", {}], ["non-null", { param: { field: "opaque" } }]] as const) {
    for (const mode of ["generate", "stream-setup", "stream-event"] as const) it(`treats ${name} param as opaque in ${mode} errors`, async () => {
      const committed = mode === "stream-event";
      const data = { native: { detail: [null, 0, false] } };
      const error = { type: "internal_server_error", code: "upstream_error", message: "safe failure", ...param };
      const envelope = { error, evidence: data };
      const event = { type: "error", error: { ...error, data, statusCode: 502, retryable: true } };
      const later = { type: "text-delta", id: "t", delta: "after" };
      const body = committed ? `data: ${JSON.stringify(event)}\n\ndata: ${JSON.stringify(later)}\n\n` : JSON.stringify(envelope);
      const server = await endpoint(body, committed ? 200 : 502, committed ? "text/event-stream" : "application/json");
      try {
        const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: mode === "generate" ? "generate" : "stream", options: { prompt: [] } });
        if (committed) {
          const ts = await collect((await model.doStream({ prompt: [] })).stream);
          assert.deepEqual(ts, [event, later]);
          assert.equal(go.error, undefined);
          assert.equal(go.parts.length, 2);
          assert.equal(go.parts[0].type, "error");
          assert.deepEqual(go.parts[0].error, { message: error.message, statusCode: 502, isRetryable: true, data });
          assert.deepEqual(go.parts[1], later);
        } else {
          await assert.rejects(Promise.resolve(mode === "generate" ? model.doGenerate({ prompt: [] }) : model.doStream({ prompt: [] })), {
            type: error.type, statusCode: 502, isRetryable: true, message: error.message,
          });
          assert.equal(go.error?.category, error.type);
          assert.equal(go.error?.code, error.code);
          assert.equal(go.error?.statusCode, 502);
          assert.equal(go.error?.isRetryable, true);
          assert.equal(go.error?.apiError?.responseBody, body);
          assert.deepEqual(go.error?.apiError?.data, envelope);
        }
        assert.equal(server.requests.length, 2);
      } finally { await server.stop(); }
    });
  }

  it("does not treat a nonregistered status/type/code combination as a trusted error", async () => {
    const error = { type: "invalid_request_error", code: "invalid_request", message: "not trusted" };
    const server = await endpoint(JSON.stringify({ error }), 502);
    try {
      const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
      await assert.rejects(Promise.resolve(model.doGenerate({ prompt: [] })), { type: error.type, statusCode: 502, message: error.message });
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options: { prompt: [] } });
      assert.equal(go.error?.category, undefined);
      assert.equal(go.error?.statusCode, 502);
      assert.equal(go.error?.isRetryable, false);
      assert.equal(go.error?.apiError?.data, undefined);
      assert.ok(!go.error?.message.includes(error.message));
      assert.equal(server.requests.length, 2);
    } finally { await server.stop(); }
  });

  it("terminates an SSE error with a nonregistered status/type/code combination", async () => {
    const event = { type: "error", error: { type: "internal_server_error", code: "upstream_error", message: "not trusted", statusCode: 503, retryable: true } };
    const later = { type: "text-delta", id: "t", delta: "after" };
    const server = await endpoint(`data: ${JSON.stringify(event)}\n\ndata: ${JSON.stringify(later)}\n\n`, 200, "text/event-stream");
    try {
      const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
      assert.deepEqual(await collect((await model.doStream({ prompt: [] })).stream), [event, later]);
      const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "stream", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.parts, [{ type: "error", error: { message: "grafana: invalid stream event", statusCode: 200, isRetryable: false } }]);
      assert.equal(server.requests.length, 2);
    } finally { await server.stop(); }
  });

  it("uses final values of repeated required error fields without interpreting param", async () => {
    const fields = '"message":"bounded message","type":"internal_server_error","code":"upstream_error","param":{"opaque":true},"statusCode":502,"retryable":true';
    for (const [payload, tsErrorType, accepted] of [
      [`"error":{${fields}},"error":null`, "response_error", false],
      [`"error":{${fields},"type":null}`, "internal_server_error", false],
      [`"error":{${fields},"code":null}`, "internal_server_error", false],
      [`"error":null,"error":{"type":null,"code":"unknown",${fields}}`, "internal_server_error", true],
    ] as const) {
      for (const streaming of [false, true]) {
        const event = `{"type":"error",${payload}}`;
        const later = { type: "text-delta", id: "t", delta: "after" };
        const body = streaming ? `data: ${event}\n\ndata: ${JSON.stringify(later)}\n\n` : `{${payload}}`;
        const server = await endpoint(body, streaming ? 200 : 502, streaming ? "text/event-stream" : "application/json");
        try {
          const model = createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant");
          const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: streaming ? "stream" : "generate", options: { prompt: [] } });
          if (streaming) {
            assert.deepEqual(await collect((await model.doStream({ prompt: [] })).stream), [JSON.parse(event), later]);
            assert.deepEqual(go.parts, accepted
              ? [{ type: "error", error: { message: "bounded message", statusCode: 502, isRetryable: true } }, later]
              : [{ type: "error", error: { message: "grafana: invalid stream event", statusCode: 200, isRetryable: false } }]);
          } else {
            await assert.rejects(Promise.resolve(model.doGenerate({ prompt: [] })), { type: tsErrorType, statusCode: 502 });
            assert.equal(go.error?.category, accepted ? "internal_server_error" : undefined);
            assert.equal(go.error?.code, accepted ? "upstream_error" : undefined);
            assert.equal(go.error?.statusCode, 502);
            assert.equal(go.error?.isRetryable, accepted);
            assert.equal(go.error?.message.includes("bounded message"), accepted);
            assert.equal(go.error?.apiError?.responseBody, accepted ? body : undefined);
            assert.deepEqual(go.error?.apiError?.data, accepted ? JSON.parse(body) : undefined);
          }
          assert.equal(server.requests.length, 2);
        } finally { await server.stop(); }
      }
    }
  });

  it("matches all registered status categories and retryability", async () => {
    const cases = [[400,"invalid_request_error","invalid_request"],[401,"authentication_error","authentication_error"],[403,"forbidden","forbidden"],[404,"model_not_found","model_not_found"],[429,"rate_limit_exceeded","rate_limit_exceeded"],[424,"failed_dependency","failed_dependency"],[500,"internal_server_error","internal_error"],[502,"internal_server_error","upstream_error"],[503,"internal_server_error","overloaded"],[504,"internal_server_error","timeout"],[499,"internal_server_error","canceled"]] as const;
    for (const [status, type, code] of cases) {
      const server = await endpoint(JSON.stringify({ error: { message: "safe message", type, param: null, code } }), status);
      try {
        let ts: any;
        try { await createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant").doGenerate({ prompt: [] }); } catch (error) { ts = error; }
        assert.ok(ts);
        const go = await captureGoClient(binary, { baseURL: server.baseURL, accessToken: "token", modelID: "assistant", mode: "generate", options: { prompt: [] } });
        assert.equal(go.error.category, ts.type); assert.equal(go.error.statusCode, ts.statusCode); assert.equal(go.error.isRetryable, ts.isRetryable);
      } finally { await server.stop(); }
    }
  });
});

describe("approval and denial presence differential", () => {
  for (const mode of ["generate","stream"] as const) it(`preserves approval IDs, opaque metadata and nested result options in ${mode}`,async()=>{
    const metadata={future:{empty:{},array:[],false:false,zero:0},openai:{itemId:"item",approvalId:"native"}};
    const approval={type:"tool-approval-request",approvalId:"native",toolCallId:"call",providerMetadata:metadata};
    const body=mode==="generate"?JSON.stringify({...unary,content:[approval]}):`data: ${JSON.stringify(approval)}\n\n`;
    const server=await endpoint(body,200,mode==="generate"?"application/json":"text/event-stream");
    try {
      const outputOptions={future:{empty:{},false:false}};
      const outputs:any[]=[{type:"execution-denied"},{type:"execution-denied",reason:""},{type:"execution-denied",reason:"policy",providerOptions:outputOptions},{type:"text",value:"",providerOptions:outputOptions},{type:"json",value:false,providerOptions:outputOptions},{type:"error-text",value:"error",providerOptions:outputOptions},{type:"error-json",value:{error:true},providerOptions:outputOptions},{type:"content",value:[{type:"text",text:"",providerOptions:outputOptions},{type:"file",data:{type:"data",data:"AQI="},mediaType:"image/png",providerOptions:outputOptions}]}];
      const options:LanguageModelV4CallOptions={prompt:[{role:"tool",content:[{type:"tool-approval-response",approvalId:"native",approved:false,providerOptions:outputOptions},...outputs.map((output,index)=>({type:"tool-result" as const,toolCallId:`c-${index}`,toolName:"lookup",output}))]}]};
      const model=createGateway({apiKey:"test",baseURL:server.baseURL})("assistant");
      let ts:any[];
      if(mode==="generate")ts=(await model.doGenerate(options)).content;else{ts=[];for await(const part of (await model.doStream(options)).stream)ts.push(part);}
      const go=await captureGoClient(binary,{baseURL:server.baseURL,accessToken:"token",modelID:"assistant",mode,options});
      assert.equal(go.error,undefined);assert.deepEqual(mode==="generate"?go.result.content:go.parts,ts);
      assert.deepEqual(server.requests[1].body,server.requests[0].body);assertValidRequest(server.requests[1].body,"approval and nested options");
    }finally{await server.stop();}
  });
});

// Direct V4 retains these options (above), while pinned high-level core normalizes them.
it("pinned high-level approval normalization drops response options only", async () => {
  const server = await endpoint(JSON.stringify(unary));
  try {
    await generateText({
      model: createGateway({ apiKey: "test", baseURL: server.baseURL })("assistant"),
      messages: [
        { role: "assistant", content: [
          { type: "tool-call", toolCallId: "call", toolName: "mcp.lookup", input: {}, providerExecuted: true },
          { type: "tool-approval-request", approvalId: "approval", toolCallId: "call" },
        ] },
        { role: "tool", content: [{ type: "tool-approval-response", approvalId: "approval", approved: false, providerExecuted: true, ...{ providerOptions: { future: { marker: true } } } }] },
      ], maxRetries: 0,
    });
    const decision = (server.requests[0].body as any).prompt.flatMap((message: any) => message.content).find((part: any) => part.type === "tool-approval-response");
    assert.deepEqual(decision, { type: "tool-approval-response", approvalId: "approval", approved: false });
  } finally { await server.stop(); }
});
