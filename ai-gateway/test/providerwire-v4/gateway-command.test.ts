import assert from "node:assert/strict";
import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { generateKeyPairSync, verify as verifySignature } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request as httpRequest, type IncomingMessage, type ServerResponse } from "node:http";
import { createServer as createTLSServer } from "node:https";
import { createServer as createNetServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import nodeProcess from "node:process";
import { after, before, describe, it } from "node:test";
import { parseJsonEventStream } from "@ai-sdk/provider-utils";
import { messagesReply } from "./native-messages";
import { createGateway, GatewayInvalidRequestError } from "@ai-sdk/gateway";
import type { JSONValue, LanguageModelV4, LanguageModelV4CallOptions, LanguageModelV4GenerateResult, LanguageModelV4StreamPart } from "@ai-sdk/provider";
import { generateText, isStepCount, jsonSchema, Output, streamText, tool } from "ai";
import { buildGoClientCapture, buildGoStreamTextCapture, captureGoClient } from "./go-client-capture";
import packageManifest from "./package.json" with { type: "json" };
import { fetchConfiguredModels } from "../../examples/configured-discovery";
import { nativeApprovalReply } from "./native-approvals";
import { nativeMetadataReply } from "./native-metadata";
import { nativeProxyEnvironment, nativeVertexProxyCertificate, startNativeProviderProxy } from "./native-provider-proxy";
import { registerBedrockCommandTests } from "./bedrock-command";
import { bedrockAuthority, bedrockControlAuthority, bedrockProfile, bedrockTestCredentials, startBedrock, verifiesConverseSignature } from "./native-bedrock";
import { loadConfig, mockId, normalizeRequestSnapshot, writeRequestSnapshots } from "../../../test/conformance/tools/common.mts";
import { normalizeCall } from "../../../test/conformance/tools/provider-parts.mts";
import { sseFixtureResponse } from "../../../test/conformance/tools/sse-fixture.mts";
import { compareWireCapture, executeWireRow } from "../../../test/conformance/tools/gateway.mts";
import { discoverMatrix, runMatrix, type Stage } from "../../../test/conformance/tools/gateway-matrix.mts";
import { command } from "../../../test/conformance/tools/gateway-runtime.mts";
import { loadReplayFixture, startReplayServer } from "../../../test/conformance/tools/replay.mts";

const BYOK_MODEL = "anthropic/request-only-native";
const BYOK_OPTIONS = { gateway: { byok: { anthropic: [{ apiKey: "request-only-key" }] } } };

const AI_GATEWAY_ROOT = resolve(import.meta.dirname, "../..");
const BACKEND_DIR = resolve(AI_GATEWAY_ROOT, "pkg");
const HOST_DIR = resolve(AI_GATEWAY_ROOT, "test/platformhost/cmd/plugin-host");
const MANIFEST_PATH = resolve(AI_GATEWAY_ROOT, "src/app-sdk-manifest.json");
const READY_TIMEOUT_MS = 30_000;
const MODEL_CATALOG_MAX_BYTES = 64 * 1024;
const ROUTE_DEADLINE = "60s";
const TEST_TOKEN = "glsa_integration_service_account_token";
const TEST_NAMESPACE = "stacks-27038";
const INTERNAL_SERVICE = "integration-internal-service";
const GATEWAY_AUDIENCE = "aigateway.ext.grafana.app";

let buildDirectory: string;
let binaryPath: string;
let hostBinaryPath: string;
let nativeProxyBinaryPath: string;
let goClientBinaryPath: string;
let goStreamTextBinaryPath: string;
let vertexWitnessCompleted = false;
let loopbackCertificate: string;
let loopbackKey: string;
const tlsFixtureOrigins = new Set<string>();

before(() => {
  buildDirectory = mkdtempSync(join(tmpdir(), "grafana-ai-gateway-build-"));
  const bundle = nodeProcess.env.AI_GATEWAY_CI_BUILD_DIR;
  const binaries = bundle ? join(bundle, "binaries", "command") : buildDirectory;
  binaryPath = join(binaries, "grafana-ai-gateway");
  nativeProxyBinaryPath = join(binaries, "grafana-ai-gateway-native-proxy");
  hostBinaryPath = join(binaries, "plugin-host");
  if (bundle) {
    const receipt = JSON.parse(readFileSync(join(bundle, "binaries", "build.json"), "utf8"));
    assert.equal(receipt.commandReady, true, "missing candidate command build receipt");
    goClientBinaryPath = goStreamTextBinaryPath = join(binaries, "go-client-capture");
  } else {
    for (const [binary, tags, directory] of [[binaryPath, [], BACKEND_DIR], [nativeProxyBinaryPath, ["-tags=gatewaytest"], BACKEND_DIR], [hostBinaryPath, [], HOST_DIR]] as const) {
      execFileSync("go", ["build", ...tags, "-o", binary, "."], {
        cwd: directory,
        stdio: "pipe",
        env: {
          ...nodeProcess.env,
          GOFLAGS: `${nodeProcess.env.GOFLAGS ? `${nodeProcess.env.GOFLAGS} ` : ""}-mod=readonly`,
        },
      });
    }
    goClientBinaryPath = buildGoClientCapture(buildDirectory);
    goStreamTextBinaryPath = buildGoStreamTextCapture(buildDirectory);
  }
  loopbackCertificate = join(buildDirectory, "loopback-cert.pem");
  loopbackKey = join(buildDirectory, "loopback-key.pem");
  execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=Gateway loopback fixture", "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", loopbackKey, "-out", loopbackCertificate], { stdio: "pipe" });
});

after(() => {
  if (buildDirectory) rmSync(buildDirectory, { recursive: true, force: true });
  if (process.env.GATEWAY_REQUIRE_VERTEX_WITNESS === "1") {
    assert.ok(vertexWitnessCompleted, "required Vertex Gateway witness did not complete");
  }
});

registerBedrockCommandTests({
  token: TEST_TOKEN,
  internalService: INTERNAL_SERVICE,
  namespace: TEST_NAMESPACE,
  audience: GATEWAY_AUDIENCE,
  capturePath: () => goClientBinaryPath,
  observe: () => FakeAgentObservability.start(),
  async start(extraArgs, extraEnv, mode = "access-token") {
    const fake = await startBedrock();
    const fallback = await FakeAnthropic.start();
    let proxy: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
    let host: GatewayProcess | undefined;
    const close = () => settleCleanup(...(host ? [() => host!.stop()] : proxy ? [() => proxy!.stop()] : []), () => fake.stop(), () => fallback.stop());
    try {
      const cert = join(buildDirectory, "bedrock-proxy.pem");
      const key = join(buildDirectory, "bedrock-proxy.key");
      if (!existsSync(cert)) {
        execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=Bedrock test proxy", "-addext", "subjectAltName=DNS:bedrock.us-east-2.amazonaws.com,DNS:bedrock-runtime.us-east-2.amazonaws.com", "-keyout", key, "-out", cert], { stdio: "pipe" });
      }
      proxy = await startNativeProviderProxy({ [bedrockAuthority]: fake.url, [bedrockControlAuthority]: fake.url }, {
        cert: readFileSync(cert), key: readFileSync(key), host: "127.0.0.1", port: 0,
      });
      const providers = {
        "aws-east": { type: "bedrock", region: "us-east-2" },
        "direct": { type: "anthropic", apiKeyEnv: "GATEWAY_TEST_ANTHROPIC_KEY", baseURL: fallback.url },
      };
      const bedrock = { provider: "aws-east", model: bedrockProfile };
      const anthropic = { provider: "direct", model: "backend-private" };
      const models = {
        "balanced": { name: "Balanced", aliases: ["assistant"], primary: bedrock },
        "bedrock-first": { name: "Bedrock first", aliases: ["primary-alias"], primary: bedrock, fallback: [anthropic] },
        "bedrock-second": { name: "Bedrock second", primary: anthropic, fallback: [bedrock] },
      };
      host = await GatewayProcess.start(nativeProxyBinaryPath, "", extraArgs, {
        ...nativeProxyEnvironment(proxy.url, cert), ...bedrockTestCredentials, ...extraEnv,
      }, mode, JSON.stringify({ providers, models }), undefined, undefined, undefined, { isolateAWS: true });
      host.nativeProxy = proxy;
      return { host, fake, fallback, close };
    } catch (error) {
      await close();
      throw error;
    }
  },
});

describe("Operator Vertex catalog", () => {
  it("discovers a Vertex alias and invokes it with the registered TypeScript and Go clients", async () => {
    const modelID = "claude-sonnet-4-6";
    const reportedModelID = "vertex-reported-model";
    const endpoint = `/v1/projects/fixture-project/locations/global/publishers/anthropic/models/${modelID}:`;
    const serviceKey = generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" });
    const credentials = JSON.stringify({ type: "service_account", client_email: "fixture@example.test", private_key: serviceKey });
    const nativeCalls: Array<{ target: string | undefined; auth: string | undefined; version: unknown; model: unknown; stream: boolean }> = [];
    let tokenCalls = 0;
    const fake = createServer(async (request, response) => {
      const chunks: Uint8Array[] = [];
      for await (const chunk of request) chunks.push(chunk as Uint8Array);
      const text = Buffer.concat(chunks).toString();
      if (request.headers.host === "oauth2.googleapis.com" && request.url === "/token" && new URLSearchParams(text).has("assertion")) {
        tokenCalls++;
        response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({ access_token: "fixture-bearer", token_type: "Bearer", expires_in: 3600 }));
        return;
      }
      if (request.headers.host !== "aiplatform.googleapis.com" || !request.url?.startsWith(endpoint)) {
        response.writeHead(404).end();
        return;
      }
      const body = JSON.parse(text);
      const stream = body.stream === true;
      nativeCalls.push({ target: request.url, auth: request.headers.authorization, version: body.anthropic_version, model: body.model, stream });
      const message = { id: "msg_vertex", type: "message", role: "assistant", model: reportedModelID, content: [], usage: { input_tokens: 2, output_tokens: 0 } };
      if (!stream) {
        response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({ ...message, content: [{ type: "text", text: "vertex answer" }], stop_reason: "end_turn", usage: { input_tokens: 2, output_tokens: 1 } }));
        return;
      }
      const events = [
        { type: "message_start", message },
        { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } },
        { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "vertex answer" } },
        { type: "content_block_stop", index: 0 },
        { type: "message_delta", delta: { stop_reason: "end_turn" }, usage: { output_tokens: 1 } },
        { type: "message_stop" },
      ];
      response.writeHead(200, { "Content-Type": "text/event-stream" }).end(events.map(event => `event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`).join(""));
    });
    await new Promise<void>(resolve => fake.listen(0, "127.0.0.1", resolve));
    const address = fake.address();
    assert.ok(address && typeof address !== "string");
    const fakeURL = `http://127.0.0.1:${address.port}`;
    const proxy = await startNativeProviderProxy({ "oauth2.googleapis.com:443": fakeURL, "aiplatform.googleapis.com:443": fakeURL }, { cert: readFileSync(nativeVertexProxyCertificate) });
    let gateway: GatewayProcess | undefined;
    try {
      const catalog = `providers:
  vertex-fixture:
    type: vertex
    auth: service-account
    serviceAccountKeyEnv: VERTEX_FIXTURE_KEY
    project: fixture-project
    location: global
models:
  vertex-canonical:
    name: Vertex fixture
    aliases: [vertex-alias]
    primary: {provider: vertex-fixture, publisher: anthropic, model: ${modelID}}
`;
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, fakeURL, [], { ...nativeProxyEnvironment(proxy.url, nativeVertexProxyCertificate), VERTEX_FIXTURE_KEY: credentials }, "access-token", catalog);
      const baseURL = gateway.baseURL;
      const ts = createGateway({ baseURL, apiKey: TEST_TOKEN });
      const expected = [{ id: "vertex-canonical", name: "Vertex fixture", specification: { specificationVersion: "v4", provider: "grafana", modelId: "vertex-canonical" }, gateway: { aliases: ["vertex-alias"], primary: { providerInstance: "vertex-fixture", provider: "vertex", providerModelId: modelID, publisher: "anthropic" }, fallbacks: [] } }];
      assert.deepEqual((await ts.getAvailableModels()).models.map(row => row.id), ["vertex-canonical"]);
      assert.deepEqual((await fetchConfiguredModels({ baseURL, headers: { Authorization: `Bearer ${TEST_TOKEN}` } })).models, expected);
      const discovered = await captureGoClient(goClientBinaryPath, { baseURL, mode: "discovery", serviceAccountToken: TEST_TOKEN });
      assert.equal(discovered.error, undefined);
      assert.deepEqual(discovered.models, expected);
      assert.equal(tokenCalls, 0);
      assert.deepEqual(nativeCalls, []);
      const model = ts("vertex-alias");
      const unary = await generateText({ model, prompt: "fixture", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      assert.equal(unary.text, "vertex answer");
      const stream = streamText({ model, prompt: "fixture", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      assert.equal(await stream.text, "vertex answer");
      assert.equal((await stream.response).modelId, reportedModelID);
      const options = { prompt: [{ role: "user", content: [{ type: "text", text: "fixture" }] }], maxOutputTokens: 32 };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL, mode, modelID: "vertex-alias", serviceAccountToken: TEST_TOKEN, options });
        assert.equal(go.error, undefined, JSON.stringify(go.error));
        assert.match(JSON.stringify(go), /vertex answer/);
      }
      assert.equal(tokenCalls, 1);
      assert.deepEqual(nativeCalls, [false, true, false, true].map(stream => ({ target: endpoint + (stream ? "streamRawPredict" : "rawPredict"), auth: "Bearer fixture-bearer", version: "vertex-2023-10-16", model: undefined, stream })));
    } finally {
      await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => proxy.stop(), () => {
        fake.closeAllConnections();
        return new Promise<void>(resolve => fake.close(() => resolve()));
      });
    }
  });
});

describe("Vertex shared fixture replay", () => {
  it("matches the pinned direct Vertex oracle through both Gateway clients", async () => {
    const modelID = "claude-haiku-4-5@20251001";
    const project = "fixture-project";
    const location = "global";
    const nativeHost = "aiplatform.googleapis.com";
    const tokenHost = "oauth2.googleapis.com";
    const modelPath = `/v1/projects/${project}/locations/${location}/publishers/anthropic/models/${modelID}`;
    const endpoint = (stream: boolean) => `${modelPath}:${stream ? "streamRawPredict" : "rawPredict"}`;
    const email = "vertex-replay@example.test";
    const bearer = "offline-vertex-gateway-token";
    const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
    const credentials = JSON.stringify({ type: "service_account", client_email: email, private_key: privateKey.export({ type: "pkcs1", format: "pem" }) });
    const toolsDir = resolve(AI_GATEWAY_ROOT, "../test/conformance/tools");
    const options = {
      prompt: [
        { role: "system" as const, content: "Give a concise forecast." },
        { role: "user" as const, content: [{ type: "text" as const, text: "What is the weather?" }] },
      ],
      maxOutputTokens: 512,
      tools: [{ type: "function" as const, name: "json", description: "Return the forecast.", inputSchema: {
        type: "object" as const, properties: { elements: { type: "array" as const } }, required: ["elements"], additionalProperties: false,
      } }],
    };
    const cases = [
      { stream: false, file: "unary-json-tool/input.response.json" },
      { stream: true, file: "json-tool-1/input.chunks.txt" },
    ].map(({ stream, file }) => {
      const path = resolve(toolsDir, "../anthropic/upstream", file);
      const fixture = readFileSync(path);
      const response = stream ? sseFixtureResponse(fixture) : fixture;
      const direct = JSON.parse(execFileSync(nodeProcess.execPath, ["--import", "tsx", "vertex-anthropic.mts"], {
        cwd: toolsDir, input: JSON.stringify({ project, location, model: modelID, options, stream, response: response.toString("base64") }), timeout: 15_000,
      }).toString());
      assert.equal(direct.request.origin, `https://${nativeHost}`);
      assert.equal(direct.request.path, endpoint(stream));
      assert.equal(direct.request.query, "");
      assert.equal(direct.request.auth, "bearer");
      assert.equal(direct.request.apiKey, false);
      assert.equal(direct.request.versionHeader, false);
      return { stream, response, direct };
    });
    let tokenCalls = 0;
    const nativeCalls: boolean[] = [];
    const violations: Error[] = [];
    const fake = createServer(async (request, response) => {
      try {
        const chunks: Buffer[] = [];
        for await (const chunk of request) chunks.push(chunk as Buffer);
        const body = Buffer.concat(chunks).toString();
        assert.equal(request.method, "POST");
        if (request.headers.host === tokenHost) {
          assert.equal(request.url, "/token");
          const form = new URLSearchParams(body);
          assert.equal(form.get("grant_type"), "urn:ietf:params:oauth:grant-type:jwt-bearer");
          const [header, payload, signature] = (form.get("assertion") ?? "").split(".");
          assert.ok(header && payload && signature);
          const claims = JSON.parse(Buffer.from(payload, "base64url").toString());
          assert.equal(claims.iss, email);
          assert.equal(claims.aud, `https://${tokenHost}/token`);
          assert.ok(verifySignature("RSA-SHA256", Buffer.from(`${header}.${payload}`), publicKey, Buffer.from(signature, "base64url")));
          tokenCalls++;
          response.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ access_token: bearer, token_type: "Bearer", expires_in: 3600 }));
          return;
        }
        assert.equal(request.headers.host, nativeHost);
        assert.equal(request.headers.authorization, `Bearer ${bearer}`);
        for (const header of ["x-api-key", "x-goog-api-key", "anthropic-version"]) assert.equal(request.headers[header], undefined);
        const row = cases.find(item => request.url === endpoint(item.stream));
        assert.ok(row, `unexpected Vertex request path ${request.url}`);
        assert.equal(request.headers["content-type"], row.direct.request.contentType);
        assert.deepEqual(JSON.parse(body), row.direct.request.body);
        nativeCalls.push(row.stream);
        response.writeHead(200, { "content-type": row.stream ? "text/event-stream" : "application/json" }).end(row.response);
      } catch (error) {
        violations.push(error as Error);
        response.writeHead(400).end();
      }
    });
    await new Promise<void>(resolve => fake.listen(0, "127.0.0.1", resolve));
    const address = fake.address();
    assert.ok(address && typeof address !== "string");
    const fakeURL = `http://127.0.0.1:${address.port}`;
    let proxy: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
    let gateway: GatewayProcess | undefined;
    try {
      proxy = await startNativeProviderProxy({ "oauth2.googleapis.com:443": fakeURL, "aiplatform.googleapis.com:443": fakeURL }, { cert: readFileSync(nativeVertexProxyCertificate) });
      const catalog = JSON.stringify({
        providers: { vertex: { type: "vertex", auth: "service-account", serviceAccountKeyEnv: "VERTEX_FIXTURE_KEY", project, location } },
        models: { "vertex-fixture": { name: "Vertex fixture", primary: { provider: "vertex", publisher: "anthropic", model: modelID } } },
      });
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, "", [], { ...nativeProxyEnvironment(proxy.url, nativeVertexProxyCertificate), VERTEX_FIXTURE_KEY: credentials }, "access-token", catalog);
      const baseURL = gateway.baseURL;
      const ts = createGateway({ baseURL, apiKey: TEST_TOKEN })("vertex-fixture");
      for (const { stream, direct } of cases) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL, mode: stream ? "stream" : "generate", modelID: "vertex-fixture", serviceAccountToken: TEST_TOKEN, options });
        assert.deepEqual(violations, []);
        assert.equal(go.error, undefined, JSON.stringify(go.error));
        if (stream) {
          const { stream: output } = await ts.doStream({ ...options, abortSignal: AbortSignal.timeout(10_000) });
          const tsParts = [];
          for await (const part of output) tsParts.push(part);
          for (const parts of [go.parts, tsParts]) {
            const normalized = normalizeCall(parts, "anthropic");
            const last = normalized.at(-1)!;
            const metadata = last.providerMetadata as Record<string, Record<string, unknown>>;
            const { gateway: { execution, routing, ...remaining }, ...native } = metadata;
            assert.ok(execution && routing);
            assert.deepEqual(remaining, {});
            last.providerMetadata = native;
            assert.deepEqual(normalized, normalizeCall(direct.output, "anthropic"));
          }
        } else {
          const result = await ts.doGenerate({ ...options, abortSignal: AbortSignal.timeout(10_000) });
          const parseToolInput = (content: LanguageModelV4GenerateResult["content"]) => content.map(part => {
            assert.equal(part.type, "tool-call");
            return { ...part, input: JSON.parse(part.input) };
          });
          const expected = { ...direct.output, content: parseToolInput(direct.output.content) };
          for (const { content, finishReason, usage, warnings, providerMetadata } of [go.result, result]) {
            assert.deepEqual({ content: parseToolInput(content), finishReason, usage, warnings: warnings ?? [] }, expected);
            const { gateway: { execution, routing, ...remaining }, ...native } = providerMetadata;
            assert.ok(execution && routing);
            assert.deepEqual(remaining, {});
            assert.deepEqual(native, direct.providerMetadata ?? {});
          }
        }
      }
      assert.deepEqual(violations, []);
      assert.equal(tokenCalls, 1);
      assert.deepEqual(nativeCalls, [false, false, true, true]);
    } finally {
      await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => proxy?.stop() ?? Promise.resolve(), () => {
        fake.closeAllConnections();
        return new Promise<void>(resolve => fake.close(() => resolve()));
      });
    }
    vertexWitnessCompleted = true;
  });
});

describe("Gateway inference stream headers", () => {
  it("flushes response headers before Chat and Messages SSE events over the plugin RPC", async () => {
    const [upstream, gateway] = await startCompatibleGateway();
    try {
      for (const route of ["v1/chat/completions", "v1/messages"]) {
        let release!: () => void;
        upstream.releaseStream = new Promise<void>(resolve => { release = resolve; });
        try {
          const response = await fetch(`${gateway.baseURL}/${route}`, {
            method: "POST",
            headers: { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" },
            body: JSON.stringify({
              model: "compatible", stream: true,
              ...(route === "v1/messages" ? { max_tokens: 64 } : {}),
              messages: [{ role: "user", content: "normal-stream" }],
            }),
            signal: AbortSignal.timeout(10_000),
          });
          assert.equal(response.status, 200);
          assert.match(response.headers.get("content-type") ?? "", /^text\/event-stream/);
          const [probe, stream] = response.body!.tee();
          const reader = probe.getReader();
          const firstRead = reader.read();
          const hasBody = await Promise.race([
            firstRead.then(() => true),
            new Promise<false>(resolve => setTimeout(() => resolve(false), 50)),
          ]);
          assert.equal(hasBody, false, "the Gateway must flush headers without writing a body event");
          release();
          await firstRead;
          const canceledProbe = reader.cancel();
          const events: unknown[] = [];
          for await (const parsed of parseJsonEventStream({ stream, schema: jsonSchema({ type: "object" }) })) {
            if (!parsed.success) throw parsed.error;
            events.push(parsed.value);
          }
          if (route === "v1/messages") {
            assert.equal((events[0] as { type: string }).type, "message_start");
            assert.equal((events.at(-1) as { type: string }).type, "message_stop");
          } else {
            assert.ok(events.some(event => (event as { choices?: Array<{ finish_reason?: string }> }).choices?.[0]?.finish_reason === "stop"));
          }
          await canceledProbe;
          assert.match(JSON.stringify(events), /hello from fake compatible stream/);
        } finally {
          release();
        }
      }
      assert.deepEqual(upstream.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => upstream.stop());
    }
  });
});

describe("Anthropic Messages adapter", () => {
  it("preserves interleaved tools and refusals through a compatible backend", async () => {
    const fake = await FakeCompatible.start();
    fake.messages = true;
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "access-token", compatibleConfig(fake.url));
      for (const refusal of [false, true]) {
        for (const streaming of [false, true]) {
          const response: Response = await fetch(`${gateway.baseURL}/v1/messages`, {
            method: "POST", headers: { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" },
            body: JSON.stringify({ model: "compatible", max_tokens: 64, stream: streaming, messages: [{ role: "user", content: refusal ? "refuse" : "weather" }] }),
            signal: AbortSignal.timeout(15_000),
          });
          assert.equal(response.status, 200);
          assert.equal(fake.requests.at(-1)?.body.store, false);
          if (!streaming) {
            const message = await response.json();
            assert.equal(message.stop_reason, refusal ? "refusal" : "tool_use");
            if (!refusal) assert.deepEqual(message.content.map((block: any) => block.input), [{ city: "Oslo" }, { city: "Rome" }]);
            continue;
          }
          assert.equal(response.headers.get("x-accel-buffering"), "no");
          type Event = { type: string; index: number; content_block?: { type: string; id: string }; delta?: { partial_json?: string; stop_reason?: string } };
          const events: Event[] = [];
          const blocks = new Map<number, { id: string; json: string; closed: boolean }>();
          for await (const parsed of parseJsonEventStream({ stream: response.body!, schema: jsonSchema<Event>({ type: "object", required: ["type"], properties: { type: { type: "string" } } }) })) {
            assert.ok(parsed.success);
            const event = parsed.value;
            events.push(event);
            assert.notEqual(event.type, "error");
            if (event.content_block?.type === "tool_use") blocks.set(event.index, { id: event.content_block.id, json: "", closed: false });
            const block = blocks.get(event.index);
            if (event.delta?.partial_json != null) {
              assert.ok(block && !block.closed);
              block.json += event.delta.partial_json;
            }
            if (event.type === "content_block_stop" && block) block.closed = true;
          }
          assert.equal(events.at(-1)?.type, "message_stop");
          assert.equal(events.find(event => event.type === "message_delta")?.delta?.stop_reason, refusal ? "refusal" : "tool_use");
          if (!refusal) assert.deepEqual([...blocks.values()].map(block => ({ id: block.id, input: JSON.parse(block.json), closed: block.closed })), [
            { id: "a", input: { city: "Oslo" }, closed: true },
            { id: "b", input: { city: "Rome" }, closed: true },
          ]);
        }
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => fake.stop()); }
  });
});

describe("structured output candidate attribution", () => {
  it("preserves actual failures and selection through both clients on configured heterogeneous routes", async () => {
    const primary = await FakeAnthropic.start();
    const secondary = await FakeOpenAI.start();
    primary.failureCode = "schema_rejected";
    secondary.failureCode = 7123;
    secondary.structuredOutput = true;
    const config = `providers:
  structured-primary:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${primary.url}
  structured-secondary:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${secondary.url}/v1
models:
  structured-route:
    name: Structured output
    aliases: [structured-alias]
    primary:
      provider: structured-primary
      model: backend-private
    fallback:
      - provider: structured-secondary
        model: backend-private
`;
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
      const options: LanguageModelV4CallOptions = {
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 64,
        responseFormat: { type: "json", name: "", schema: { type: "object", properties: { value: { type: "string" } } } },
      };
      for (const scenario of [
        { name: "noneligible", primary: 400, secondaryFails: false, secondaryCalls: 0, status: 424 },
        { name: "exhausted", primary: 503, secondaryFails: true, secondaryCalls: 1, status: 502 },
        { name: "secondary-selected", primary: 503, secondaryFails: false, secondaryCalls: 1, status: undefined },
      ]) {
        primary.failureStatus = scenario.primary;
        secondary.failWithSecret = scenario.secondaryFails;
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            const counts = [primary.requests.length, secondary.requests.length];
            let metadata: any;
            if (language === "go") {
              const result = await captureGoClient(goClientBinaryPath, {
                baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
                modelID: "structured-alias", mode, options,
              });
              assert.equal(result.error?.statusCode, scenario.status);
              metadata = scenario.status === undefined
                ? mode === "generate" ? result.result.providerMetadata : result.partMetadata.at(-1)
                : result.error.apiError.data.providerMetadata;
            } else {
              const model = gateway.client()("structured-alias");
              if (scenario.status !== undefined) {
                await assert.rejects(async () => mode === "generate" ? await model.doGenerate(options) : await model.doStream(options), (error: any) => {
                  assert.equal(error.statusCode, scenario.status);
                  metadata = error.cause.data.providerMetadata;
                  return true;
                });
              } else if (mode === "generate") {
                metadata = (await model.doGenerate(options)).providerMetadata;
              } else {
                const parts = await collectGatewayStream((await model.doStream(options)).stream);
                metadata = (parts.at(-1) as any).providerMetadata;
              }
            }
            if (scenario.status !== undefined) {
              if (language === "go") {
                const high = await captureGoClient(goClientBinaryPath, {
                  baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
                  modelID: "structured-alias", mode: `structured-${mode}`, options,
                });
                assert.equal(high.error?.statusCode, scenario.status);
                assert.deepEqual(high.error.apiError.data.providerMetadata, metadata);
              } else {
                const highOptions: { model: LanguageModelV4; prompt: string; maxOutputTokens: number; maxRetries: number; output: ReturnType<typeof Output.json> } = { model: gateway.client()("structured-alias"), prompt: "normal-stream", maxOutputTokens: 64, maxRetries: 0, output: Output.json() };
                if (mode === "generate") {
                  await assert.rejects(() => generateText(highOptions), (error: any) => {
                    assert.deepEqual(error.cause.data.providerMetadata, metadata);
                    return true;
                  });
                } else {
                  const failures: any[] = [];
                  await streamText({ ...highOptions, onError: ({ error }) => { failures.push(error); } }).consumeStream();
                  assert.equal(failures.length, 1);
                  assert.deepEqual(failures[0].cause.data.providerMetadata, metadata);
                }
              }
            }
            if (scenario.status === undefined) {
              if (language === "go") {
                const high = await captureGoClient(goClientBinaryPath, {
                  baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
                  modelID: "structured-alias", mode: `structured-${mode}`, options,
                });
                assert.equal(high.error, undefined);
                assert.equal(high.text, '{"value":"ok"}');
                assert.deepEqual(high.providerMetadata, metadata);
              } else {
                const highOptions: { model: LanguageModelV4; prompt: string; maxOutputTokens: number; maxRetries: number; output: ReturnType<typeof Output.json> } = { model: gateway.client()("structured-alias"), prompt: "normal-stream", maxOutputTokens: 64, maxRetries: 0, output: Output.json() };
                if (mode === "generate") {
                  const high = await generateText(highOptions);
                  assert.deepEqual(high.output, { value: "ok" });
                  assert.deepEqual(high.providerMetadata, metadata);
                } else {
                  const high = streamText(highOptions);
                  await high.consumeStream();
                  assert.deepEqual(await high.output, { value: "ok" });
                  assert.deepEqual(await high.providerMetadata, metadata);
                }
              }
            }
            const execution = metadata?.gateway?.execution;
            assert.ok(execution, `${scenario.name} ${language} ${mode}: execution evidence missing`);
            assert.equal(execution.requestedModelId, "structured-alias");
            assert.equal(execution.canonicalModelId, "structured-route");
            assert.equal(execution.attempts.length, 1 + scenario.secondaryCalls);
            assert.equal(execution.attempts[0].provider, "anthropic");
            assert.equal(execution.attempts[0].modelId, "backend-private");
            assert.equal(execution.attempts[0].outcome, "failed");
            assert.equal(execution.attempts[0].providerInstance, "structured-primary");
            assert.equal(execution.attempts[0].error.statusCode, scenario.primary);
            assert.equal(execution.attempts[0].error.type, "api_error");
            assert.equal(execution.attempts[0].error.code, "schema_rejected");
            assert.equal(execution.attempts[0].error.message, "provider-secret-response [REDACTED] backend-private");
            if (scenario.secondaryCalls) {
              assert.equal(execution.attempts[1].provider, "openai");
              assert.equal(execution.attempts[1].modelId, "backend-private");
              assert.equal(execution.attempts[1].outcome, scenario.secondaryFails ? "failed" : "selected");
              assert.equal(execution.attempts[1].providerInstance, "structured-secondary");
              if (scenario.secondaryFails) {
                assert.equal(execution.attempts[1].error.statusCode, 502);
                assert.equal(execution.attempts[1].error.type, "server_error");
                assert.equal(execution.attempts[1].error.code, 7123);
              }
              else assert.equal(execution.attempts[1].error, undefined);
            }
            const calls = 2;
            assert.deepEqual([primary.requests.length - counts[0], secondary.requests.length - counts[1]], [calls, scenario.secondaryCalls * calls]);
            const evidence = JSON.stringify(execution);
            for (const excluded of [primary.url, secondary.url, "x-private-provider", "backend-private-request", "responseHeaders", "responseBody", "isRetryable", "willFallback"]) {
              assert.ok(!evidence.includes(excluded), `unapproved detail ${excluded}`);
            }
          }
        }
      }
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => primary.stop(), () => secondary.stop());
    }
  });

  it("sends JSON-schema response formats to compatible backends that enable structured outputs through both clients", async () => {
    const compatible = await FakeCompatible.start();
    compatible.structuredOutput = true;
    const config = `providers:
  structured-compatible:
    type: openai-compatible
    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY
    baseURL: ${compatible.url}/v1
    supportsStructuredOutputs: true
models:
  structured-compatible-route:
    name: Structured compatible output
    primary:
      provider: structured-compatible
      model: backend-private
`;
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
      const modelID = "structured-compatible-route";
      const options: LanguageModelV4CallOptions = {
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 64,
        responseFormat: { type: "json", name: "", schema: { type: "object", properties: { value: { type: "string" } } } },
      };
      for (const mode of ["generate", "stream"] as const) {
        for (const language of ["go", "typescript"] as const) {
          const before = compatible.requests.length;
          let warnings: readonly any[] | undefined;
          if (language === "go") {
            const low = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode, options });
            assert.equal(low.error, undefined);
            warnings = mode === "generate" ? low.result.warnings : streamStartWarnings(low.parts);
            const high = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode: `structured-${mode}`, options });
            assert.equal(high.error, undefined);
            assert.equal(high.text, '{"value":"ok"}');
          } else {
            const model = gateway.client()(modelID);
            if (mode === "generate") {
              warnings = (await model.doGenerate(options)).warnings;
            } else {
              warnings = streamStartWarnings(await collectGatewayStream((await model.doStream(options)).stream));
            }
            const highOptions: { model: LanguageModelV4; prompt: string; maxOutputTokens: number; maxRetries: number; output: ReturnType<typeof Output.json> } = { model: gateway.client()(modelID), prompt: "normal-stream", maxOutputTokens: 64, maxRetries: 0, output: Output.json() };
            if (mode === "generate") {
              assert.deepEqual((await generateText(highOptions)).output, { value: "ok" });
            } else {
              const high = streamText(highOptions);
              await high.consumeStream();
              assert.deepEqual(await high.output, { value: "ok" });
            }
          }
          assert.deepEqual(responseFormatWarnings(warnings), [], `${language} ${mode}: responseFormat warning`);
          const formats = compatible.requests.slice(before).map((request) => (request.body.response_format as { type?: string } | undefined)?.type);
          assert.deepEqual(formats, ["json_schema", "json_object"], `${language} ${mode}: backend response formats`);
        }
      }
      assert.deepEqual(compatible.violations, []);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => compatible.stop());
    }
  });
});

function streamStartWarnings(parts: readonly any[]): readonly any[] | undefined {
  const start = parts.find((part) => part.type === "stream-start");
  assert.ok(start, "stream has no stream-start part");
  return start.warnings;
}

function responseFormatWarnings(warnings: readonly any[] | undefined): unknown[] {
  return (warnings ?? []).filter((warning) => warning.type === "unsupported" && warning.feature === "responseFormat");
}

describe("output-derived metadata continuation", () => {
  for (const family of ["anthropic", "openai", "compatible"] as const) {
    for (const fallback of [false, true]) {
      for (const store of family === "openai" ? [false, true] : [false]) {
        it(`${family} ${fallback ? "fallback" : "direct"} store=${store} preserves actual output in separate unary and streaming client paths`, async () => {
          const anthropic = await FakeAnthropic.start();
          const openai = await FakeOpenAI.start();
          const compatible = await FakeCompatible.start();
          const candidates = { anthropic, openai, compatible };
          candidates[family].metadata = true;
          const loser = family === "anthropic" ? "openai" : "anthropic";
          if (fallback) {
            if (loser === "anthropic") anthropic.failureStatus = 503;
            else openai.failWithSecret = true;
          }
          const config = `providers:
  anthropic:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${anthropic.url}
  openai:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${openai.url}/v1
  compatible:
    type: openai-compatible
    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY
    baseURL: ${compatible.url}/v1
    providerName: google
models:
  metadata:
    name: Metadata
    primary:
      provider: ${fallback ? loser : family}
      model: backend-private
${fallback ? `    fallback:\n      - provider: ${family}\n        model: backend-private\n` : ""}`;
          let gateway: GatewayProcess | undefined;
          try {
            gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
            const model = gateway.client()("metadata");
            for (const path of ["ts-unary", "ts-stream", "go-unary", "go-stream"] as const) {
              const before = Object.fromEntries(Object.entries(candidates).map(([key, fake]) => [key, fake.requests.length]));
              let executions = 0;
              if (path.startsWith("ts")) {
                const options = { model, prompt: "metadata", maxOutputTokens: 64, providerOptions: { openai: { store } }, stopWhen: isStepCount(2), maxRetries: 0, tools: { weather: tool({ inputSchema: jsonSchema<{ city: string }>({ type: "object", properties: { city: { type: "string" } }, required: ["city"] }), execute: async ({ city }) => { assert.equal(city, "Rio"); executions++; return "sunny"; } }) } };
                if (path === "ts-unary") await generateText(options);
                else await streamText(options).consumeStream();
              } else {
                const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "metadata", mode: path === "go-unary" ? "metadata-unary-replay" : "metadata-stream-replay", options: { prompt: [{ role: "user", content: [{ type: "text", text: "metadata" }] }], maxOutputTokens: 64, providerOptions: { openai: { store } }, tools: [{ type: "function", name: "weather", inputSchema: { type: "object", properties: { city: { type: "string" } } } }] } });
                assert.equal(go.error, undefined);
                executions = go.executions;
              }
              assert.equal(executions, 1, path);
              for (const [key, fake] of Object.entries(candidates)) {
                const requests = fake.requests.slice(before[key]);
                assert.equal(requests.length, key === family || (fallback && key === loser) ? 2 : 0, `${path}: ${key}`);
                for (const request of requests) assert.equal(request.body.stream ?? false, path.endsWith("stream"), `${path}: native selector`);
              }
              const replay = candidates[family].requests.at(-1)!.body;
              if (family === "anthropic") {
                const blocks = (replay.messages as any[]).filter(message => message.role === "assistant").flatMap(message => message.content);
                assert.deepEqual(blocks.find(block => block.type === "tool_use").caller, { type: "direct" });
                assert.equal(blocks.find(block => block.type === "thinking").signature, "returned-signature");
                assert.equal(blocks.find(block => block.type === "redacted_thinking").data, "returned-redacted");
              } else if (family === "openai") {
                const input = replay.input as any[];
                if (store) {
                  assert.ok(input.some(item => item.type === "item_reference" && item.id === "msg-metadata"));
                  assert.ok(input.some(item => item.type === "item_reference" && item.id === "rs-metadata"));
                } else {
                  assert.equal(input.find(item => item.role === "assistant").phase, "commentary");
                  assert.equal(input.find(item => item.type === "reasoning").encrypted_content, "returned-encrypted");
                }
              } else {
                const call = (replay.messages as any[]).find(message => message.tool_calls)?.tool_calls[0];
                assert.equal(call?.extra_content?.google?.thought_signature, "returned-thought-signature");
              }
            }
            for (const fake of Object.values(candidates)) assert.deepEqual(fake.violations, []);
          } finally {
            await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => anthropic.stop(), () => openai.stop(), () => compatible.stop());
          }
        });
      }
    }
  }
});

describe("metadata observation policies", () => {
  it("keeps caller metadata and independent consumer observation unchanged with operator capture off or metadata-only", async () => {
    const observer = await FakeAgentObservability.start();
    const seen: unknown[] = [];
    try {
      for (const enabled of [false, true]) {
        const args = enabled ? ["--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`, "--no-agento11y.tls"] : [];
        const [fake, gateway] = await startGateway(args, { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" });
        fake.metadata = true;
        try {
          const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "metadata observation" }] }], maxOutputTokens: 64 };
          const unary = await gateway.client()("assistant").doGenerate(options);
          const stream = await collectGatewayStream((await gateway.client()("assistant").doStream(options)).stream);
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode: "metadata-observe", options });
          assert.equal(go.error, undefined);
          assert.deepEqual(go.observedUnary, [unary.providerMetadata ?? null, ...unary.content.map(part => part.providerMetadata ?? null)]);
          assert.deepEqual(go.observedStream, go.returnedStream);
          assert.deepEqual(go.returnedStream, stream.map(part => "providerMetadata" in part ? part.providerMetadata ?? null : null));
          seen.push({ content: unary.content, metadata: unary.providerMetadata, stream, observedUnary: go.observedUnary, observedStream: go.observedStream });
          const caller = JSON.stringify(seen.at(-1));
          assert.ok(caller.includes("returned-signature"));
          assert.ok(caller.includes("returned-redacted"));
          for (const credential of [TEST_TOKEN, "integration-anthropic-key", "integration-agento11y-key"]) assert.ok(!caller.includes(credential));
          assert.deepEqual(fake.violations, []);
        } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
      }
      assert.deepEqual(seen[0], seen[1]);
      await observer.waitForGenerations(4);
      const exported = JSON.stringify(observer.generations);
      for (const value of ["returned-signature", "returned-redacted", "metadata observation", "integration-anthropic-key"]) assert.ok(!exported.includes(value));
      assert.deepEqual(observer.violations, []);
    } finally { await observer.stop(); }
  });
});

describe("stack-catalog routes through the authenticated command", () => {
  it("isolates and rotates saved Vertex signing identities across clients", async () => {
    const catalogAccounts = ["first", "other", "rotated", "rejected", "operator", "ambient"].map(label => {
      const key = generateKeyPairSync("rsa", { modulusLength: 2048 });
      const email = `${label}-account@example.invalid`;
      const privateKey = key.privateKey.export({ type: "pkcs1", format: "pem" });
      const bearer = `synthetic-vertex-bearer-${label}`;
      return { label, email, privateKey, publicKey: key.publicKey, bearer };
    });
    const [first, other, rotated, rejected, operator, ambient] = catalogAccounts;
    const serviceAccountDocument = (account: typeof first) => JSON.stringify({
      type: "service_account", client_email: account.email, private_key: account.privateKey,
    });
    const adcFile = join(buildDirectory, "saved-vertex-synthetic-adc.json");
    writeFileSync(adcFile, serviceAccountDocument(ambient), { mode: 0o600 });
    const modelID = "claude-sonnet-4-5";
    const effectiveID = "claude-sonnet-4-5@20250929";
    const rotatedID = "claude-fixture-future";
    const rotatedLatestID = `${rotatedID}@latest`;
    const discoveredID = "claude-sonnet-4-6";
    const endpoint = (model: string, stream: boolean) =>
      `/v1/projects/saved-project/locations/global/publishers/anthropic/models/${model}:${stream ? "streamRawPredict" : "rawPredict"}`;
    const exchanges: string[] = [];
    const publisherReads: string[] = [];
    const inference: Array<{ label: string; target: string | undefined; stream: boolean }> = [];
    const violations: string[] = [];
    const rejectionSentinel = "vertex-saved-oauth-response-marker";
    const heldPrompt = "hold-saved-vertex-sse";
    let closeHeld!: () => void;
    const heldClosed = new Promise<void>(resolve => { closeHeld = resolve; });
    const fake = createServer(async (request, response) => {
      const chunks: Uint8Array[] = [];
      for await (const chunk of request) chunks.push(chunk as Uint8Array);
      const payload = Buffer.concat(chunks).toString();
      try {
        if (request.headers.host === "oauth2.googleapis.com") {
          assert.equal(request.method, "POST");
          assert.equal(request.url, "/token");
          const form = new URLSearchParams(payload);
          assert.equal(form.get("grant_type"), "urn:ietf:params:oauth:grant-type:jwt-bearer");
          const [header, claims, signature] = (form.get("assertion") ?? "").split(".");
          const jwt = JSON.parse(Buffer.from(claims, "base64url").toString());
          const account = catalogAccounts.find(item => item.email === jwt.iss);
          assert.ok(account && account !== ambient && account !== operator);
          assert.equal(jwt.aud, "https://oauth2.googleapis.com/token");
          assert.ok(verifySignature("RSA-SHA256", Buffer.from(`${header}.${claims}`), account.publicKey, Buffer.from(signature, "base64url")));
          exchanges.push(account.label);
          if (account === rejected) {
            response.writeHead(401, { "Content-Type": "application/json" }).end(JSON.stringify({
              error: "invalid_grant", error_description: `${rejectionSentinel} ${account.email} ${account.bearer}`,
            }));
            return;
          }
          response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
            access_token: account.bearer, token_type: "Bearer", expires_in: 3600,
          }));
          return;
        }
        if (request.method === "GET") {
          assert.equal(request.headers.host, "aiplatform.googleapis.com");
          assert.equal(request.url, "/v1beta1/publishers/anthropic/models?pageSize=100");
          assert.equal(request.headers["x-goog-user-project"], undefined);
          assert.equal(payload, "");
          assert.equal(request.headers.authorization, `Bearer ${rotated.bearer}`);
          publisherReads.push(rotated.label);
          response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
            publisherModels: [
              { name: `publishers/anthropic/models/${discoveredID}`, versionId: "1" },
              { name: `publishers/anthropic/models/${rotatedID}`, versionId: "2" },
            ],
          }));
          return;
        }
        assert.equal(request.method, "POST");
        assert.equal(request.headers.host, "aiplatform.googleapis.com");
        assert.equal(request.headers["x-api-key"], undefined);
        assert.equal(request.headers["x-goog-user-project"], undefined);
        const body = JSON.parse(payload);
        assert.equal(body.anthropic_version, "vertex-2023-10-16");
        assert.equal(body.model, undefined);
        const account = catalogAccounts.find(item => request.headers.authorization === `Bearer ${item.bearer}`);
        assert.ok(account && account !== ambient && account !== operator && account !== rejected);
        const stream = body.stream === true;
        inference.push({ label: account.label, target: request.url, stream });
        const expectedID = account === rotated
          ? payload.includes("from-discovery") ? discoveredID : stream && !payload.includes(heldPrompt) ? rotatedLatestID : rotatedID
          : effectiveID;
        assert.equal(request.url, endpoint(expectedID, stream));
        const message = { id: "msg_saved_vertex", type: "message", role: "assistant", model: "actual-saved-vertex", content: [], usage: { input_tokens: 2, output_tokens: 0 } };
        const answer = `saved ${account.label}`;
        if (!stream) {
          response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
            ...message, content: [{ type: "text", text: answer }], stop_reason: "end_turn", usage: { input_tokens: 2, output_tokens: 1 },
          }));
          return;
        }
        const events = [
          { type: "message_start", message },
          { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } },
          { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: answer } },
          { type: "content_block_stop", index: 0 },
          { type: "message_delta", delta: { stop_reason: "end_turn" }, usage: { output_tokens: 1 } },
          { type: "message_stop" },
        ];
        const frame = (event: typeof events[number]) => `event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`;
        response.writeHead(200, { "Content-Type": "text/event-stream" });
        if (payload.includes(heldPrompt)) {
          response.once("close", closeHeld);
          response.write(events.slice(0, 3).map(frame).join(""));
          return;
        }
        response.end(events.map(frame).join(""));
      } catch {
        violations.push("unexpected saved Vertex request");
        response.writeHead(500).end();
      }
    });
    await new Promise<void>(resolve => fake.listen(0, "127.0.0.1", resolve));
    const address = fake.address();
    assert.ok(address && typeof address !== "string");
    const fakeURL = `http://127.0.0.1:${address.port}`;
    const proxy = await startNativeProviderProxy({ "oauth2.googleapis.com:443": fakeURL, "aiplatform.googleapis.com:443": fakeURL }, { cert: readFileSync(nativeVertexProxyCertificate) });
    let gateway: GatewayProcess | undefined;
    try {
      const operatorCatalog = `providers:
  gcp:
    type: vertex
    project: operator-project
    location: global
    auth: service-account
    serviceAccountKeyEnv: SAVED_VERTEX_TEST_OPERATOR
models:
  balanced:
    name: Operator collision
    aliases: [assistant]
    primary: {provider: gcp, publisher: anthropic, model: ${modelID}}
`;
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, fakeURL, [], {
        ...nativeProxyEnvironment(proxy.url, nativeVertexProxyCertificate),
        SAVED_VERTEX_TEST_OPERATOR: serviceAccountDocument(operator),
        GOOGLE_APPLICATION_CREDENTIALS: adcFile,
        GOOGLE_CLOUD_QUOTA_PROJECT: "ambient-quota",
      }, "access-token", operatorCatalog);
      const baseURL = gateway.baseURL;
      const safe = (body: string) => {
        for (const item of catalogAccounts) {
          assert.equal(body.includes(item.email) || body.includes(item.bearer), false, "credential marker must not escape");
        }
        assert.equal(body.includes("PRIVATE KEY") || body.includes(rejectionSentinel), false, "OAuth response detail must not escape");
      };
      const headers = { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" };
      const catalogURL = (name: string) => `${baseURL}/modelcatalogs/${name}`;
      const save = async (name: string, account: typeof first, model: string, method: "POST" | "PUT" = "POST", serveAllModels = false) => {
        const response = await fetch(method === "POST" ? `${baseURL}/modelcatalogs` : catalogURL(name), {
          method, headers, signal: AbortSignal.timeout(5_000),
          body: JSON.stringify({
            apiVersion: "aigateway.ext.grafana.app/v1alpha1", kind: "ModelCatalog", metadata: { name },
            spec: {
              providers: { gcp: { type: "vertex", project: "saved-project", location: "global", serveAllModels, modelBlocklist: ["anthropic/claude-sonnet-4@20250514"] } },
              models: { balanced: { name: "Saved", aliases: ["assistant", "gcp/google/literal-alias"], primary: { provider: "gcp", publisher: "anthropic", model } } },
            },
            secure: { gcp: { create: JSON.stringify({ clientEmail: account.email, privateKey: account.privateKey }) } },
          }),
        });
        const body = await response.text();
        safe(body);
        assert.equal(response.status, method === "POST" ? 201 : 200, body);
        const secure = JSON.parse(body).secure.gcp;
        assert.deepEqual(Object.keys(secure), ["name"]);
      };
      await save("team-a", first, modelID);
      await save("team-b", other, modelID);
      await save("team-rejected", rejected, modelID);
      const rows = await fetchConfiguredModels({ baseURL: catalogURL("team-a"), headers });
      assert.deepEqual(rows.models.map(row => row.gateway?.primary), [{ providerInstance: "gcp", provider: "vertex", providerModelId: modelID, publisher: "anthropic" }]);
      assert.equal(exchanges.length, 0);
      assert.equal(inference.length, 0);

      const options = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "fixture" }] }], maxOutputTokens: 32 };
      const goCall = (name: string, mode: "generate" | "stream", selector = "assistant") =>
        captureGoClient(goClientBinaryPath, { baseURL: catalogURL(name), serviceAccountToken: TEST_TOKEN, modelID: selector, mode, options });
      const tsModel = (name: string, selector = "assistant") => createGateway({ baseURL: catalogURL(name), apiKey: TEST_TOKEN })(selector);
      const assertAttempt = (metadata: unknown, requestedModelId: string, canonicalModelId: string, nativeModelId: string) => {
        const execution = (metadata as { gateway?: { execution?: Record<string, unknown> } } | undefined)?.gateway?.execution;
        assert.ok(execution, "missing saved Vertex execution overview");
        assert.equal(execution.requestedModelId, requestedModelId);
        assert.equal(execution.canonicalModelId, canonicalModelId);
        assert.deepEqual(execution.attempts, [{ providerInstance: "gcp", provider: "vertex", publisher: "anthropic", modelId: nativeModelId, outcome: "selected" }]);
      };
      for (const id of [`gcp/${modelID}`, `gcp/google/${modelID}`, "gcp/google/gemini-3", "gcp/anthropic/", "gcp/anthropic/claude-sonnet-4"]) {
        const refused = await goCall("team-a", "generate", id);
        assert.equal(refused.error?.statusCode, 404, id);
        assert.match(JSON.stringify(refused.error), /model_not_found/);
      }
      assert.equal(exchanges.length, 0);
      assert.equal(inference.length, 0);
      const [a, b] = await Promise.all([
        generateText({ model: tsModel("team-a", "gcp/google/literal-alias"), prompt: "first", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) }),
        goCall("team-b", "stream"),
      ]);
      assert.equal(a.text, "saved first");
      assertAttempt(a.providerMetadata, "gcp/google/literal-alias", "balanced", modelID);
      assert.equal(b.error, undefined, JSON.stringify(b.error));
      assert.match(JSON.stringify(b), /saved other/);
      assertAttempt(b.partMetadata.at(-1), "assistant", "balanced", modelID);
      await save("team-a", rotated, rotatedID, "PUT", true);
      const ordinaryClient = createGateway({ baseURL: catalogURL("team-a"), apiKey: TEST_TOKEN, fetch: async (input, init) => {
        const response = await fetch(input, init);
        if (new URL(input instanceof Request ? input.url : String(input)).pathname.endsWith("/config")) safe(await response.clone().text());
        return response;
      } });
      const qualified = `gcp/anthropic/${discoveredID}`;
      const discovered = await ordinaryClient.getAvailableModels();
      assert.deepEqual(discovered.models.map(model => model.id), ["balanced", qualified]);
      assert.match(discovered.models[1].description ?? "", /project access not checked/);
      const companion = await fetchConfiguredModels({ baseURL: catalogURL("team-a"), headers });
      const hinted = companion.models.find(row => row.id === qualified);
      assert.deepEqual(hinted?.gateway?.primary, { providerInstance: "gcp", provider: "vertex", publisher: "anthropic", providerModelId: discoveredID });
      const goDiscovered = await captureGoClient(goClientBinaryPath, { baseURL: catalogURL("team-a"), serviceAccountToken: TEST_TOKEN, mode: "discovery" });
      assert.equal(goDiscovered.error, undefined);
      assert.deepEqual(goDiscovered.models, companion.models);
      const legacy = await goCall("team-a", "generate", `gcp/${rotatedID}`);
      assert.equal(legacy.error?.statusCode, 404);
      const qualifiedLatest = `gcp/anthropic/${rotatedLatestID}`;
      const streamed = streamText({ model: ordinaryClient(qualifiedLatest), prompt: "after rotation", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      const [newUnary, newSSE] = await Promise.all([goCall("team-a", "generate"), streamed.text]);
      assert.equal(newUnary.error, undefined, JSON.stringify(newUnary.error));
      assert.match(JSON.stringify(newUnary), /saved rotated/);
      assertAttempt(newUnary.result.providerMetadata, "assistant", "balanced", rotatedID);
      assert.equal(newSSE, "saved rotated");
      assertAttempt(await streamed.providerMetadata, qualifiedLatest, qualifiedLatest, rotatedLatestID);
      const discoveredCall = await generateText({ model: ordinaryClient(qualified), prompt: "from-discovery", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      assert.equal(discoveredCall.text, "saved rotated");
      assertAttempt(discoveredCall.providerMetadata, qualified, qualified, discoveredID);

      const abort = new AbortController();
      const deadline = AbortSignal.timeout(10_000);
      try {
        const response = await fetch(`${catalogURL("team-a")}/language-model`, {
          method: "POST",
          headers: { ...headers, "ai-language-model-id": "assistant", "ai-language-model-specification-version": "4", "ai-language-model-streaming": "true" },
          signal: AbortSignal.any([abort.signal, deadline]),
          body: JSON.stringify({ ...options, prompt: [{ role: "user", content: [{ type: "text", text: heldPrompt }] }] }),
        });
        assert.equal(response.status, 200);
        const reader = response.body!.getReader();
        const decoder = new TextDecoder();
        let seen = "";
        while (!seen.includes("saved rotated")) {
          const part = await reader.read();
          assert.equal(part.done, false, "the native stream must remain open until the caller cancels");
          seen += decoder.decode(part.value, { stream: true });
        }
        safe(seen);
      } finally {
        abort.abort();
      }
      const tooSlow = new Promise<never>((_, reject) => {
        if (deadline.aborted) reject(deadline.reason);
        else deadline.addEventListener("abort", () => reject(deadline.reason), { once: true });
      });
      await Promise.race([heldClosed, tooSlow]);

      const failed = await goCall("team-rejected", "generate");
      assert.equal(failed.error?.statusCode, 502);
      safe(JSON.stringify(failed));
      assert.match(JSON.stringify(failed), /upstream token exchange failed/);
      for (const path of [`${baseURL}/modelcatalogs`, catalogURL("team-a")]) {
        const response = await fetch(path, { headers, signal: AbortSignal.timeout(5_000) });
        assert.equal(response.status, 200);
        safe(await response.text());
      }
      assert.deepEqual(publisherReads, ["rotated"]);
      assert.deepEqual(exchanges.sort(), ["first", "other", "rejected", "rotated", "rotated", "rotated", "rotated", "rotated"]);
      assert.deepEqual(inference.sort((x, y) => x.label.localeCompare(y.label) || Number(x.stream) - Number(y.stream)), [
        { label: "first", target: endpoint(effectiveID, false), stream: false },
        { label: "other", target: endpoint(effectiveID, true), stream: true },
        { label: "rotated", target: endpoint(rotatedID, false), stream: false },
        { label: "rotated", target: endpoint(discoveredID, false), stream: false },
        { label: "rotated", target: endpoint(rotatedLatestID, true), stream: true },
        { label: "rotated", target: endpoint(rotatedID, true), stream: true },
      ]);
      assert.deepEqual(violations, []);
      const metrics = await gateway.metrics();
      await gateway.stop();
      safe(gateway.stderr + metrics);
    } finally {
      await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => proxy.stop(), () => {
        fake.closeAllConnections();
        return new Promise<void>(resolve => fake.close(() => resolve()));
      });
    }
  });

  const CATALOG_KEY = "integration-stack-catalog-key";
  const CATALOG_NAME = "team";

  async function createCatalog(gateway: GatewayProcess, primary: string, key: string, method: "POST" | "PUT" = "POST") {
    const url = `${gateway.baseURL}/modelcatalogs${method === "PUT" ? `/${CATALOG_NAME}` : ""}`;
    const body = {
      apiVersion: "aigateway.ext.grafana.app/v1alpha1",
      kind: "ModelCatalog",
      metadata: { name: CATALOG_NAME },
      spec: {
        providers: { claude: { type: "anthropic" } },
        models: { "team-model": { name: "Team model", aliases: ["team"], primary: { provider: "claude", model: primary } } },
      },
      secure: { claude: { create: key } },
    };
    const response = await fetch(url, { method, headers: { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" }, body: JSON.stringify(body), signal: AbortSignal.timeout(5_000) });
    const text = await response.text();
    assert.equal(response.status, method === "POST" ? 201 : 200, text);
    assert.equal(text.includes(key), false);
  }

  it("discovers and invokes a catalog through both registered clients with its decrypted key", async () => {
    const [native, gateway] = await startCloudGateway();
    native.backendModel = "catalog-native";
    native.apiKey = CATALOG_KEY;
    try {
      await createCatalog(gateway, "catalog-native", CATALOG_KEY);
      const baseURL = `${gateway.baseURL}/modelcatalogs/${CATALOG_NAME}`;
      const expected = [{
        id: "team-model", name: "Team model",
        specification: { specificationVersion: "v4", provider: "grafana", modelId: "team-model" },
        gateway: { aliases: ["team"], primary: { providerInstance: "claude", provider: "anthropic", providerModelId: "catalog-native" }, fallbacks: [] },
      }];
      const stock = await createGateway({ baseURL, apiKey: TEST_TOKEN }).getAvailableModels();
      assert.deepEqual(stock.models.map(row => row.id), ["team-model"]);
      const companion = await fetchConfiguredModels({ baseURL, headers: { Authorization: `Bearer ${TEST_TOKEN}` } });
      assert.deepEqual(companion.models, expected);
      const discovered = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, mode: "discovery" });
      assert.equal(discovered.error, undefined);
      assert.deepEqual(discovered.models, expected);

      const model = createGateway({ baseURL, apiKey: TEST_TOKEN })("team");
      const unary = await generateText({ model, prompt: "catalog-unary", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      assert.equal(unary.text, "hello from fake Anthropic");
      const streamed = streamText({ model, prompt: "normal-stream", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
      assert.equal(await streamed.text, "hello from fake Anthropic stream");
      assert.equal(await streamed.finishReason, "stop");
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 32 };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, modelID: "team-model", mode, options });
        assert.equal(go.error, undefined, JSON.stringify(go.error));
        assert.ok(JSON.stringify(go).includes(mode === "stream" ? "hello from fake Anthropic stream" : "hello from fake Anthropic"));
      }

      const refused = { ...options, providerOptions: { gateway: { byok: { bedrock: [{ accessKeyId: "dummy-request-id", secretAccessKey: "dummy-request-secret" }] } } } };
      for (const mode of ["generate", "stream"] as const) {
        await assert.rejects(async () => mode === "generate" ? await model.doGenerate(refused) : await model.doStream(refused), (error: any) => {
          assert.equal(error.statusCode, 400);
          assert.doesNotMatch(String(error.message), /dummy-request/);
          return true;
        });
        const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, modelID: "team-model", mode, options: refused });
        assert.equal(go.error?.statusCode, 400);
      }
      assert.equal(native.requests.length, 4);
      assert.ok(native.requests.every(request => request.apiKey === CATALOG_KEY));
      assert.deepEqual(native.violations, []);
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="catalog"\} 11$/m);
      assert.match(metrics, /model="catalog"/);
      await gateway.stop();
      assert.equal((gateway.stderr + metrics).includes(CATALOG_KEY), false);
      assert.equal(metrics.includes("team-model"), false);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });

  it("serves listed native OpenAI HTTPS in saved catalogs and BYOK but refuses listed plaintext", async () => {
    const configured = await FakeAnthropic.start();
    const native = await FakeOpenAI.start();
    const plaintext = await FakeOpenAI.start(false);
    native.backendModel = "catalog-openai";
    native.accountKeys = ["catalog-openai-key", "byok-openai-key"];
    let gateway: GatewayProcess | undefined;
    try {
      const httpsBase = `${native.url}/v1`;
      const httpBase = `${plaintext.url}/v1`;
      gateway = await GatewayProcess.start(binaryPath, configured.url, [], { GF_PLUGIN_CUSTOM_ENDPOINTS: `${httpsBase},${httpBase}` }, "cloud-gateway");
      const host = gateway;
      const catalog = (baseURL: string) => ({
        apiVersion: "aigateway.ext.grafana.app/v1alpha1", kind: "ModelCatalog", metadata: { name: CATALOG_NAME },
        spec: {
          providers: { responses: { type: "openai", baseURL } },
          models: { "team-model": { name: "Team model", primary: { provider: "responses", model: native.backendModel } } },
        },
        secure: { responses: { create: "catalog-openai-key" } },
      });
      const save = (baseURL: string) => fetch(`${host.baseURL}/modelcatalogs`, {
        method: "POST", headers: { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" },
        body: JSON.stringify(catalog(baseURL)), signal: AbortSignal.timeout(5_000),
      });
      const rejected = await save(httpBase);
      assert.equal(rejected.status, 400);
      const refusal = await rejected.text();
      assert.match(refusal, /providers\.responses\.baseURL must use HTTPS/);
      assert.ok(!refusal.includes(httpBase));
      const created = await save(httpsBase);
      assert.equal(created.status, 201, await created.text());
      const catalogBase = `${host.baseURL}/modelcatalogs/${CATALOG_NAME}`;
      const request: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "openai fixture" }] }], maxOutputTokens: 32 };
      const account = (baseURL: string) => ({ ...request, providerOptions: { gateway: { byok: { openai: [{ apiKey: "byok-openai-key", baseURL }] } } } });
      for (const [baseURL, modelID, options] of [
        [catalogBase, "team-model", request],
        [host.baseURL, `openai/${native.backendModel}`, account(httpsBase)],
      ] as const) {
        const ts = await createGateway({ baseURL, apiKey: TEST_TOKEN })(modelID).doGenerate(options);
        const go = await captureGoClient(goClientBinaryPath, { baseURL, modelID, options, mode: "generate", serviceAccountToken: TEST_TOKEN });
        assert.equal(go.error, undefined);
        assert.deepEqual(go.result.content, ts.content);
      }
      const modelID = `openai/${native.backendModel}`;
      await assert.rejects(async () => host.client()(modelID).doGenerate(account(httpBase)), (error: unknown) => {
        assert.equal((error as { statusCode?: number }).statusCode, 400);
        return true;
      });
      const bad = await captureGoClient(goClientBinaryPath, { baseURL: host.baseURL, modelID, options: account(httpBase), mode: "generate", serviceAccountToken: TEST_TOKEN });
      assert.equal(bad.error?.statusCode, 400);
      assert.ok(!JSON.stringify(bad.error).includes(httpBase));
      assert.deepEqual(native.requests.map(request => request.apiKey), ["Bearer catalog-openai-key", "Bearer catalog-openai-key", "Bearer byok-openai-key", "Bearer byok-openai-key"]);
      assert.deepEqual(native.violations, []);
      assert.equal(plaintext.requests.length, 0);
      assert.equal(configured.requests.length, 0);
    } finally { await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => plaintext.stop(), () => native.stop(), () => configured.stop()); }
  });

  it("finishes a marked catalog stream after an unmarked operation hits the host deadline", async () => {
    const [native, gateway] = await startCloudGateway([], undefined, {}, ["--route-deadline", "1s", "--honor-long-running"]);
    native.backendModel = "catalog-native";
    native.apiKey = CATALOG_KEY;
    native.holdModelListing = true;
    let releaseStream!: () => void;
    native.normalStreamGate = new Promise<void>(resolve => { releaseStream = resolve; });
    try {
      await createCatalog(gateway, "catalog-native", CATALOG_KEY);
      const baseURL = `${gateway.baseURL}/modelcatalogs/${CATALOG_NAME}`;
      const model = createGateway({ baseURL, apiKey: TEST_TOKEN })("team");
      const signal = AbortSignal.timeout(8_000);
      const { stream } = await model.doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 32,
        abortSignal: signal,
      });
      const reader = stream.getReader();
      assert.equal((await reader.read()).value?.type, "stream-start");
      reader.releaseLock();

      const bounded = await fetch(`${baseURL}/available-models?provider=claude`, {
        method: "POST",
        headers: { Authorization: `Bearer ${TEST_TOKEN}` },
        signal,
      });
      assert.equal(bounded.status, 504, await bounded.text());
      await native.waitForCancellation("model-listing");

      releaseStream();
      const parts = await collectGatewayStream(stream);
      assert.equal(parts.at(-1)?.type, "finish");
      assert.equal(parts.some(part => part.type === "error"), false);
      assert.equal(parts.filter(part => part.type === "text-delta").map(part => part.delta).join(""), "hello from fake Anthropic stream");
      assert.deepEqual(native.violations, []);
    } finally {
      releaseStream();
      await settleCleanup(() => gateway.stop(), () => native.stop());
    }
  });

  it("applies a catalog edit on the next call", async () => {
    const [native, gateway] = await startCloudGateway();
    native.backendModel = "catalog-native";
    native.apiKey = CATALOG_KEY;
    native.accountKeys = ["integration-edited-catalog-key"];
    try {
      await createCatalog(gateway, "catalog-native", CATALOG_KEY);
      const baseURL = `${gateway.baseURL}/modelcatalogs/${CATALOG_NAME}`;
      const options = { prompt: [{ role: "user", content: [{ type: "text", text: "catalog-edit" }] }], maxOutputTokens: 32 };
      assert.equal((await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, modelID: "team", mode: "generate", options })).error, undefined);
      native.backendModel = "catalog-edited";
      await createCatalog(gateway, "catalog-edited", "integration-edited-catalog-key", "PUT");
      assert.equal((await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, modelID: "team", mode: "generate", options })).error, undefined);
      assert.deepEqual(native.requests.map(request => [request.apiKey, request.body.model]), [[CATALOG_KEY, "catalog-native"], ["integration-edited-catalog-key", "catalog-edited"]]);
      assert.deepEqual(native.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });

  it("refuses unlisted custom endpoints of request accounts and stack catalogs before any connection", async () => {
    let connections = 0;
    const listener = createNetServer(socket => { connections++; socket.destroy(); });
    await new Promise<void>(resolve => listener.listen(0, "127.0.0.1", resolve));
    const port = (listener.address() as { port: number }).port;
    const [native, gateway] = await startCloudGateway([], undefined, { GF_PLUGIN_CUSTOM_ENDPOINTS: `https://127.0.0.1:${port}/team` });
    try {
      const prompt: LanguageModelV4CallOptions["prompt"] = [{ role: "user", content: [{ type: "text", text: "byok-unlisted" }] }];
      const model = createGateway({ baseURL: gateway.baseURL, apiKey: TEST_TOKEN })(BYOK_MODEL);
      for (const baseURL of [`https://127.0.0.1:${port}/teams`, `http://127.0.0.1:${port}/team`, `https://localhost:${port}/team`, `https://127.0.0.1:${port}/team/../admin`]) {
        const options: LanguageModelV4CallOptions = { prompt, maxOutputTokens: 32, providerOptions: { gateway: { byok: { anthropic: [{ apiKey: "request-only-key", baseURL }] } } } };
        for (const mode of ["generate", "stream"] as const) {
          let failure: any;
          try {
            if (mode === "generate") await model.doGenerate(options);
            else await collectGatewayStream((await model.doStream(options)).stream);
          } catch (error) { failure = error; }
          assert.equal(failure?.statusCode, 400, `${baseURL} ${mode}`);
          assert.equal(failure.isRetryable, false);
          assert.match(failure.message, /providerOptions\.gateway\.byok requires supported provider arrays with valid accounts/);
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: BYOK_MODEL, mode, options });
          assert.equal(go.error?.statusCode, 400, `${baseURL} ${mode}`);
          assert.equal(go.error.isRetryable, false);
          assert.match(go.error.message, /providerOptions\.gateway\.byok requires supported provider arrays with valid accounts/);
          for (const exported of [JSON.stringify(failure.cause?.data ?? null), JSON.stringify(go.error)]) {
            assert.equal(exported.includes(`:${port}`), false);
            assert.equal(exported.includes("request-only-key"), false);
          }
        }
      }
      const catalog = {
        apiVersion: "aigateway.ext.grafana.app/v1alpha1",
        kind: "ModelCatalog",
        metadata: { name: CATALOG_NAME },
        spec: {
          providers: { claude: { type: "anthropic", baseURL: `https://127.0.0.1:${port}/teams` } },
          models: { "team-model": { name: "Team model", primary: { provider: "claude", model: "unlisted-model" } } },
        },
        secure: { claude: { create: CATALOG_KEY } },
      };
      const created = await fetch(`${gateway.baseURL}/modelcatalogs`, { method: "POST", headers: { Authorization: `Bearer ${TEST_TOKEN}`, "Content-Type": "application/json" }, body: JSON.stringify(catalog), signal: AbortSignal.timeout(5_000) });
      const refusal = await created.text();
      assert.equal(created.status, 400, refusal);
      assert.match(refusal, /modelcatalog: providers\.claude\.baseURL is not a listed custom endpoint/);
      assert.equal(refusal.includes(`:${port}`), false);
      assert.equal(refusal.includes(CATALOG_KEY), false);
      assert.equal(connections, 0, "an unlisted endpoint receives no connection");
      assert.equal(native.requests.length, 0);
      await gateway.stop();
      assert.equal(gateway.stderr.includes(`:${port}`), false);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop(), () => new Promise<void>(resolve => listener.close(() => resolve()))); }
  });

  it("surfaces the platform's Kubernetes Status for a missing catalog as a client error", async () => {
    const [native, gateway] = await startCloudGateway();
    try {
      const baseURL = `${gateway.baseURL}/modelcatalogs/missing`;
      const raw = await fetch(`${baseURL}/config`, { headers: { Authorization: `Bearer ${TEST_TOKEN}` } });
      assert.equal(raw.status, 404);
      assert.equal((await raw.json()).status, "Failure");
      await assert.rejects(createGateway({ baseURL, apiKey: TEST_TOKEN }).getAvailableModels(), (error: unknown) => (error as { statusCode?: number }).statusCode === 404);
      const model = createGateway({ baseURL, apiKey: TEST_TOKEN })("team");
      await assert.rejects(async () => model.doGenerate({ prompt: [] }), (error: unknown) => (error as { statusCode?: number }).statusCode === 404);
      for (const mode of ["discovery", "generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, modelID: "team", mode, options: { prompt: [] } });
        assert.equal(go.error?.statusCode, 404, mode);
      }
      assert.equal(native.requests.length, 0);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });
});

describe("native option forwarding through the authenticated command", () => {
  for (const family of ["anthropic", "openai", "compatible"] as const) {
    it(`uses ${family} defaults when clients omit output-token limits`, async () => {
      const [fake, gateway] = family === "anthropic" ? await startGateway() : family === "openai" ? await startOpenAIGateway() : await startCompatibleGateway();
      const modelID = family === "anthropic" ? "assistant" : family;
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }] };
      try {
        const model = gateway.client()(modelID);
        for (const mode of ["generate", "stream"] as const) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode, options });
          await assertNativeOptionClientResults(go, model, options, mode);
          assert.deepEqual(fake.requests.at(-2)!.body, fake.requests.at(-1)!.body);
        }
        const result = await generateText({ model, prompt: "normal-stream", maxRetries: 0, abortSignal: AbortSignal.timeout(10_000) });
        assert.equal(result.finishReason, "stop");
        assert.equal(result.text, family === "anthropic" ? "hello from fake Anthropic" : family === "openai" ? "hello from fake openai" : "hello from fake compatible");
        assert.equal(fake.requests.length, 5);
        assert.ok(singleHeader(fake.requests.at(-1)!.headers["user-agent"])!.split(/\s/).includes(`ai/${packageManifest.dependencies.ai}`));
        for (const request of fake.requests) {
          if (family === "anthropic") assert.equal(request.body.max_tokens, 4096);
          else assert.equal(Object.hasOwn(request.body, family === "openai" ? "max_output_tokens" : "max_tokens"), false);
        }
        assert.deepEqual(fake.violations, []);
      } finally {
        await settleCleanup(() => gateway.stop(), () => fake.stop());
      }
    });

    it(`preserves ${family} consumed scopes and ordinary values in both clients and modes`, async () => {
      const [fake, gateway] = family === "anthropic" ? await startGateway() : family === "openai" ? await startOpenAIGateway() : await startCompatibleGateway();
      const modelID = family === "anthropic" ? "assistant" : family;
      const nested = { null: null, false: false, zero: 0, empty: "", array: [], object: {} };
      const options: LanguageModelV4CallOptions = family === "anthropic" ? {
        maxOutputTokens: 64,
        tools: [{ type: "function", name: "lookup", inputSchema: {}, providerOptions: { anthropic: { allowedCallers: [], eagerInputStreaming: false } } }],
        providerOptions: { anthropic: { unknown: nested, model: "ignored" }, other: { role: "ordinary" } },
        prompt: [
          { role: "assistant", content: [{ type: "tool-call", toolCallId: "call", toolName: "lookup", input: {}, providerOptions: { anthropic: { caller: { type: "direct" } } } }] },
          { role: "tool", content: [{ type: "tool-result", toolCallId: "call", toolName: "lookup", output: { type: "text", value: "done normal-stream" }, providerOptions: { anthropic: { caller: { type: "direct" } } } }] },
        ],
      } : family === "openai" ? {
        maxOutputTokens: 64,
        providerOptions: { azure: { store: false, model: "ignored", reasoningEffort: "low" }, irrelevant: nested },
        prompt: [{ role: "assistant", content: [
          { type: "text", text: "answer", providerOptions: { azure: { phase: "final_answer", itemId: "msg_supplied" } } },
          { type: "reasoning", text: "thought", providerOptions: { azure: { itemId: "rs_supplied", reasoningEncryptedContent: "supplied-encrypted" } } },
        ] }],
      } : {
        maxOutputTokens: 64,
        providerOptions: { "compatible-backend": { user: "raw", extension: { ignored: true } }, openaiCompatible: { user: "fixed" }, compatibleBackend: { user: "camel", max_completion_tokens: 29, extension: nested, headers: { Authorization: "ordinary-body-value" }, messages: [], tools: [], stream: false }, anthropic: { model: "ignored" } },
        prompt: [{ role: "user", providerOptions: { openaiCompatible: { priority: "high" } }, content: [
          { type: "text", text: "normal-stream", providerOptions: { openaiCompatible: { sentiment: "positive", nested } } },
          { type: "text", text: "two" },
        ] }],
      };
      const original = JSON.stringify(options);
      try {
        for (const mode of ["generate", "stream"] as const) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode, options });
          await assertNativeOptionClientResults(go, gateway.client()(modelID), options, mode);
          const goBody = fake.requests.at(-2)!.body;
          const tsBody = fake.requests.at(-1)!.body;
          assert.deepEqual(tsBody, goBody);
          assert.equal(tsBody.model, "backend-private");
          if (family === "anthropic") {
            assert.equal(tsBody.container, undefined);
            const definitions = tsBody.tools as Array<Record<string, unknown>>;
            assert.deepEqual(definitions[0]!.allowed_callers, []);
            assert.equal(definitions[0]!.eager_input_streaming, undefined);
            const messages = tsBody.messages as Array<{ content: Array<Record<string, unknown>> }>;
            assert.deepEqual(messages[0]!.content[0]!.caller, { type: "direct" });
            assert.equal(messages[1]!.content[0]!.caller, undefined);
          } else if (family === "openai") {
            const input = tsBody.input as Array<Record<string, unknown>>;
            assert.equal(input[0]!.phase, "final_answer");
            assert.equal(input[1]!.id, "rs_supplied");
            assert.equal(input[1]!.encrypted_content, "supplied-encrypted");
          } else {
            assert.equal(tsBody.user, "camel");
            assert.equal(tsBody.max_completion_tokens, 29);
            assert.deepEqual(tsBody.extension, nested);
            const messages = tsBody.messages as Array<{ priority: string; content: Array<Record<string, unknown>> }>;
            assert.equal(messages[0]!.priority, "high");
            assert.equal(messages[0]!.content[0]!.sentiment, "positive");
            assert.deepEqual(messages[0]!.content[0]!.nested, nested);
          }
          assert.equal(JSON.stringify(options), original);
        }
        assert.equal(fake.requests.length, 4);
        assert.deepEqual(fake.violations, []);
      } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
    });
  }

  for (const family of ["anthropic", "openai"] as const) {
    for (const configuredFallback of [false, true]) {
      it(`forwards ${family} hosted MCP settings and history with fallback=${configuredFallback}`, async () => {
        const observer = await FakeAgentObservability.start();
        let primary: FakeAnthropic | FakeOpenAI | undefined;
        let secondary: FakeAnthropic | FakeOpenAI | undefined;
        let gateway: GatewayProcess | undefined;
        const serverURL = "https://mcp.example.test/tools";
        const serverName = "private-mcp-server";
        const remoteToken = "private-mcp-authorization";
        const remoteHeader = "private-mcp-header";
        try {
          primary = family === "anthropic" ? await FakeAnthropic.start() : await FakeOpenAI.start();
          if (configuredFallback) {
            secondary = family === "anthropic" ? await FakeAnthropic.start() : await FakeOpenAI.start();
            if (primary instanceof FakeAnthropic) primary.failureStatus = 503;
            else primary.failWithSecret = true;
          }
          const config = family === "anthropic"
            ? secondary ? anthropicFallbackConfig(primary.url, secondary.url) : anthropicConfig(primary.url)
            : openAIConfig(primary.url, secondary?.url);
          gateway = await GatewayProcess.start(binaryPath, "", [
            "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
            "--no-agento11y.tls",
          ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" }, "access-token", config);
          const prompt: LanguageModelV4CallOptions["prompt"] = [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }];
          const options: LanguageModelV4CallOptions = family === "anthropic"
            ? {
              prompt: [...prompt, { role: "assistant", content: [
                { type: "tool-call", toolCallId: "private-mcp-call", toolName: "lookup", input: {}, providerExecuted: true, providerOptions: { anthropic: { type: "mcp-tool-use", serverName } } },
                { type: "tool-result", toolCallId: "private-mcp-call", toolName: "lookup", output: { type: "json", value: "private-mcp-result" } },
              ] }],
              providerOptions: { anthropic: { mcpServers: [{ type: "url", name: serverName, url: serverURL, authorizationToken: remoteToken, toolConfiguration: { enabled: true, allowedTools: ["lookup"] } }] } },
            }
            : {
              prompt,
              tools: [{ type: "provider", id: "openai.mcp", name: "remote", args: { serverLabel: serverName, serverUrl: serverURL, authorization: remoteToken, headers: { "X-MCP-Key": remoteHeader }, allowedTools: ["lookup"] } }],
            };
          const original = JSON.stringify(options);
          const modelID = family === "anthropic" ? "assistant" : "openai";
          const candidates = secondary ? [primary, secondary] : [primary];
          for (const mode of ["generate", "stream"] as const) {
            const before = candidates.map(candidate => candidate.requests.length);
            const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode, options });
            await assertNativeOptionClientResults(go, gateway.client()(modelID), options, mode);
            for (const [index, candidate] of candidates.entries()) {
              const requests = candidate.requests.slice(before[index]);
              assert.equal(requests.length, 2);
              assert.deepEqual(requests[0]!.body, requests[1]!.body);
              for (const { body, apiKey, headers } of requests) {
                assert.equal(body.model, "backend-private");
                assert.equal(body.stream ?? false, mode === "stream");
                assert.equal(apiKey, family === "anthropic" ? "integration-anthropic-key" : "Bearer integration-openai-key");
                assert.equal(headers["x-mcp-key"], undefined);
                if (family === "anthropic") {
                  assert.deepEqual(body.mcp_servers, [{ type: "url", name: serverName, url: serverURL, authorization_token: remoteToken, tool_configuration: { enabled: true, allowed_tools: ["lookup"] } }]);
                  const assistant = (body.messages as Array<{ role: string; content: unknown[] }>).find(message => message.role === "assistant");
                  assert.deepEqual(assistant?.content, [
                    { type: "mcp_tool_use", id: "private-mcp-call", name: "lookup", input: {}, server_name: serverName },
                    { type: "mcp_tool_result", tool_use_id: "private-mcp-call", content: "private-mcp-result", is_error: false },
                  ]);
                } else {
                  assert.deepEqual(body.tools, [{ type: "mcp", server_label: serverName, server_url: serverURL, authorization: remoteToken, headers: { "X-MCP-Key": remoteHeader }, allowed_tools: ["lookup"], require_approval: "never" }]);
                }
              }
              assert.deepEqual(candidate.violations, []);
            }
            assert.equal(JSON.stringify(options), original);
          }
          await observer.waitForGenerations(4);
          const metrics = await gateway.metrics();
          await gateway.stop();
          const captured = JSON.stringify({ metrics, logs: gateway.stderr, generations: observer.generations });
          for (const value of [serverURL, serverName, remoteToken, remoteHeader, "private-mcp-call", "private-mcp-result"]) assert.ok(!captured.includes(value));
          assert.deepEqual(observer.violations, []);
        } finally {
          await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), ...(secondary ? [() => secondary!.stop()] : []), ...(primary ? [() => primary!.stop()] : []), () => observer.stop());
        }
      });
    }
  }

  it("preserves OpenAI-first and Azure-fallback item-reference semantics", async () => {
    const [fake, gateway] = await startOpenAIGateway();
    try {
      for (const namespace of ["openai", "azure"] as const) {
        const options: LanguageModelV4CallOptions = {
          providerOptions: namespace === "openai" ? { openai: { store: true }, azure: { store: false } } : { azure: { store: true } },
          prompt: [{ role: "assistant", content: [{ type: "text", text: "history", providerOptions: { openai: { itemId: "msg_openai" }, azure: { itemId: "msg_azure" } } }] }],
        };
        for (const mode of ["generate", "stream"] as const) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "openai", mode, options });
          await assertNativeOptionClientResults(go, gateway.client()("openai"), options, mode);
          assert.deepEqual(fake.requests.at(-1)!.body, fake.requests.at(-2)!.body);
          assert.deepEqual(fake.requests.at(-1)!.body.input, [{ type: "item_reference", id: `msg_${namespace}` }]);
          assert.equal(fake.requests.at(-1)!.body.store, true);
        }
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("rejects concrete bypasses but not ignored scope values in both clients and modes", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const attempts: LanguageModelV4CallOptions[] = [
        { prompt: [], providerOptions: { compatibleBackend: { model: "other" } } },
        { prompt: [], providerOptions: { compatibleBackend: { response_format: { type: "json_object" } } } },
        { prompt: [{ role: "system", content: "system", providerOptions: { openaiCompatible: { role: "tool" } } }] },
        { prompt: [{ role: "assistant", content: [{ type: "tool-call", toolCallId: "call", toolName: "lookup", input: {}, providerOptions: { openaiCompatible: { function: { name: "other", arguments: "{}" } } } }] }] },
      ];
      for (const mode of ["generate", "stream"] as const) {
        for (const options of attempts) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "compatible", mode, options });
          assert.equal(go.error?.statusCode, 400);
          const model = gateway.client()("compatible");
          await assert.rejects(async () => mode === "generate" ? await model.doGenerate(options) : await model.doStream(options), (error: unknown) => GatewayInvalidRequestError.isInstance(error));
        }
      }
      assert.equal(fake.requests.length, 0);
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "assistant", content: [{ type: "text", text: "normal-stream", providerOptions: { openaiCompatible: { role: "tool", type: "ignored" } } }] }], providerOptions: { CompatibleBackend: { model: "ignored" } } };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "compatible", mode, options });
        await assertNativeOptionClientResults(go, gateway.client()("compatible"), options, mode);
      }
      assert.equal(fake.requests.length, 4);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("protects Anthropic execution controls without rejecting safe contextual history", async () => {
    const [fake, gateway] = await startGateway();
    try {
      const attempts: LanguageModelV4CallOptions[] = [
        { prompt: [], providerOptions: { anthropic: { container: { skills: [{ type: "anthropic", skillId: "skill" }] } } } },
        { prompt: [], providerOptions: { anthropic: { container: { id: "container_private_id" } } } },
        { prompt: [], providerOptions: { anthropic: { container: { id: "container_private_id", skills: [{ type: "anthropic", skillId: "skill" }] } } } },
        { prompt: [], providerOptions: { anthropic: { fallbacks: "default" } } },
      ];
      for (const mode of ["generate", "stream"] as const) {
        for (const options of attempts) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
          assert.equal(go.error?.statusCode, 400);
          assert.doesNotMatch(JSON.stringify(go.error), /container_private_id/);
          const model = gateway.client()("assistant");
          await assert.rejects(async () => mode === "generate" ? await model.doGenerate(options) : await model.doStream(options), (error: unknown) => GatewayInvalidRequestError.isInstance(error) && !String((error as any).cause?.responseBody).includes("container_private_id"));
        }
      }
      assert.equal(fake.requests.length, 0);
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "assistant", content: [{ type: "text", text: "normal-stream", providerOptions: { anthropic: { type: "compaction" } } }] }], providerOptions: { anthropic: { mcpServers: [], container: null, fallbacks: null }, irrelevant: { type: "mcp-tool-use" } } };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
        await assertNativeOptionClientResults(go, gateway.client()("assistant"), options, mode);
      }
      assert.equal(fake.requests.length, 4);
      for (const { body } of fake.requests) {
        const messages = body.messages as Array<{ content: Array<Record<string, unknown>> }>;
        assert.equal(messages[0]!.content[0]!.type, "compaction");
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("admits policied Anthropic skills for every namespace and refuses unlisted ones in both clients and modes", async () => {
    const fake = await FakeAnthropic.start();
    const config = `providers:\n  anthropic-primary:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${fake.url}\nmodels:\n  grafana/skills:\n    name: Skills\n    primary:\n      provider: anthropic-primary\n      model: backend-private\n      skills:\n        allow:\n          - type: anthropic\n            skillId: pptx\n          - type: custom\n            skillId: skill_01custom\n    aliases:\n      - skills\n`;
    const codeExecution = { type: "provider" as const, id: "anthropic.code_execution_20250825" as const, name: "code_execution", args: {} };
    const listed: LanguageModelV4CallOptions = {
      prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 64, tools: [codeExecution],
      providerOptions: { anthropic: { container: { skills: [{ type: "anthropic", skillId: "pptx" }, { type: "custom", providerReference: { anthropic: "skill_01custom" } }] } } },
    };
    const unlisted: LanguageModelV4CallOptions = { ...listed, providerOptions: { anthropic: { container: { skills: [{ type: "anthropic", skillId: "xlsx" }] } } } };
    const gateways: GatewayProcess[] = [];
    try {
      for (const namespace of [TEST_NAMESPACE, "stacks-41557"]) {
        gateways.push(await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config, undefined, undefined, namespace));
      }
      for (const gateway of gateways) {
        for (const mode of ["generate", "stream"] as const) {
          const before = fake.requests.length;
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "skills", mode, options: listed });
          assert.equal(go.error, undefined);
          const model = gateway.client()("skills");
          if (mode === "generate") await model.doGenerate(listed);
          else await collectGatewayStream((await model.doStream(listed)).stream);
          assert.equal(fake.requests.length, before + 2);
          for (const request of fake.requests.slice(before)) {
            assert.deepEqual(request.body.container, { skills: [{ type: "anthropic", skill_id: "pptx" }, { type: "custom", skill_id: "skill_01custom" }] });
            const betas = String(request.headers["anthropic-beta"]).split(",");
            for (const beta of ["code-execution-2025-08-25", "skills-2025-10-02", "files-api-2025-04-14"]) assert.ok(betas.includes(beta), beta);
          }
          const refused = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "skills", mode, options: unlisted });
          assert.equal(refused.error?.statusCode, 400);
          await assert.rejects(async () => mode === "generate" ? await model.doGenerate(unlisted) : await model.doStream(unlisted), (error: unknown) => GatewayInvalidRequestError.isInstance(error) && !String((error as any).cause?.responseBody).includes("xlsx"));
          assert.equal(fake.requests.length, before + 2);
        }
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(...gateways.map(gateway => () => gateway.stop()), () => fake.stop()); }
  });

  it("forwards a BYOK custom skill and container ID to the caller's account", async () => {
    const [native, gateway] = await startCloudGateway();
    try {
      const base = byokOptions("anthropic", ["request-only-key"]);
      const options: LanguageModelV4CallOptions = { ...base, providerOptions: { ...base.providerOptions, anthropic: { container: { id: "container_byok", skills: [{ type: "custom", providerReference: { anthropic: "skill_01byok" } }] } } } };
      for (const mode of ["generate", "stream"] as const) {
        const before = native.requests.length;
        const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: BYOK_MODEL, mode, options });
        assert.equal(go.error, undefined);
        const model = gateway.client()(BYOK_MODEL);
        if (mode === "generate") await model.doGenerate(options);
        else await collectGatewayStream((await model.doStream(options)).stream);
        assert.equal(native.requests.length, before + 2);
        for (const request of native.requests.slice(before)) {
          assert.deepEqual(request.body.container, { id: "container_byok", skills: [{ type: "custom", skill_id: "skill_01byok" }] });
        }
      }
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });

  it("keeps concurrent scoped extensions isolated and caller options immutable", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const inputs: LanguageModelV4CallOptions[] = Array.from({ length: 12 }, (_, index) => ({
        prompt: [{ role: "user", content: [{ type: "text", text: `request-${index} normal-stream`, providerOptions: { openaiCompatible: { scoped_marker: index } } }] }],
        providerOptions: { compatibleBackend: { call_marker: index } },
      }));
      const original = JSON.stringify(inputs);
      await Promise.all(inputs.map(async (options, index) => {
        if (index % 2 === 0) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "compatible", mode: index % 4 === 0 ? "generate" : "stream", options });
          assert.equal(go.error, undefined);
          if (index % 4 !== 0) {
            assert.equal(go.canceled, false);
            assertNativeOptionStream(go.parts);
          }
        } else {
          const model = gateway.client()("compatible");
          if (index % 4 === 1) await model.doGenerate(options);
          else assertNativeOptionStream(await collectGatewayStream((await model.doStream(options)).stream));
        }
      }));
      assert.equal(JSON.stringify(inputs), original);
      assert.equal(fake.requests.length, inputs.length);
      for (const { body } of fake.requests) {
        const message = (body.messages as Array<Record<string, unknown>>)[0]!;
        assert.equal(message.content, `request-${body.call_marker} normal-stream`);
        assert.equal(message.scoped_marker, body.call_marker);
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });
});

async function assertNativeOptionClientResults(go: Awaited<ReturnType<typeof captureGoClient>>, model: LanguageModelV4, options: LanguageModelV4CallOptions, mode: "generate" | "stream") {
  assert.equal(go.error, undefined);
  if (mode === "generate") {
    const result = await model.doGenerate(options);
    assert.equal(result.finishReason.unified, "stop");
    assert.deepEqual(go.result.content, result.content);
    assert.deepEqual(go.result.finishReason, result.finishReason);
    assert.deepEqual(go.result.usage, result.usage);
    assert.deepEqual(go.result.providerMetadata, result.providerMetadata);
    return result.providerMetadata;
  } else {
    assert.equal(go.canceled, false);
    const parts = await collectGatewayStream((await model.doStream(options)).stream);
    assert.deepEqual(assertNativeOptionStream(go.parts), assertNativeOptionStream(parts));
    const finish = parts.at(-1) as Extract<LanguageModelV4StreamPart, { type: "finish" }>;
    assert.deepEqual(go.parts.at(-1).providerMetadata, finish.providerMetadata);
    return finish.providerMetadata;
  }
}

function assertNativeOptionStream(parts: Array<{ type: string; delta?: string }>) {
  assert.ok(parts.every(part => part.type !== "error"));
  const finishes = parts.filter(part => part.type === "finish");
  assert.equal(finishes.length, 1);
  assert.equal(parts.at(-1)?.type, "finish");
  const finish = finishes[0] as Extract<LanguageModelV4StreamPart, { type: "finish" }>;
  assert.equal(finish.finishReason.unified, "stop");
  return {
    text: parts.filter(part => part.type === "text-delta").map(part => part.delta).join(""),
    finishReason: finish.finishReason,
    usage: finish.usage,
  };
}

describe("mapped configured fallback", () => {
  it("consumes native namespaces in a heterogeneous configured order in both clients and modes", async () => {
    const anthropic = await FakeAnthropic.start();
    const openai = await FakeOpenAI.start();
    const compatible = await FakeCompatible.start();
    let gateway: GatewayProcess | undefined;
    const config = `providers:
  anthropic:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${anthropic.url}
  openai:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${openai.url}/v1
  compatible:
    type: openai-compatible
    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY
    baseURL: ${compatible.url}/v1
    providerName: compatible-backend
models:
  mapped:
    name: Mapped
    primary:
      provider: anthropic
      model: backend-private
    fallback:
      - provider: openai
        model: backend-private
      - provider: compatible
        model: backend-private
`;
    const nested = { null: null, false: false, zero: 0, empty: "", array: [], object: {} };
    const options: LanguageModelV4CallOptions = {
      prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream", providerOptions: { openaiCompatible: { sentiment: "positive" }, anthropic: { cacheControl: { type: "ephemeral" } } } }] }],
      maxOutputTokens: 64,
      headers: { "x-ordinary": "native-header" },
      tools: [{ type: "function", name: "lookup", inputSchema: {}, providerOptions: { anthropic: { allowedCallers: [] } } }],
      providerOptions: { openai: { store: false }, azure: { store: true }, compatibleBackend: { user: "camel", extension: nested }, "compatible-backend": { user: "raw" }, irrelevant: nested },
    };
    const original = JSON.stringify(options);
    try {
      gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
      for (const winner of [0, 1, 2, 3]) {
        anthropic.failureStatus = winner > 0 ? 503 : undefined;
        openai.failWithSecret = winner > 1;
        compatible.failWithSecret = winner > 2;
        for (const mode of ["generate", "stream"] as const) {
          const counts = [anthropic.requests.length, openai.requests.length, compatible.requests.length];
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "mapped", mode, options });
          let metadata: any;
          if (winner < 3) metadata = await assertNativeOptionClientResults(go, gateway.client()("mapped"), options, mode);
          else {
            let failure: any;
            try {
              const model = gateway.client()("mapped");
              if (mode === "generate") await model.doGenerate(options);
              else await collectGatewayStream((await model.doStream(options)).stream);
            } catch (error) { failure = error; }
            assert.equal(failure?.statusCode, 502);
            assert.equal(go.error?.statusCode, 502);
            assert.equal(go.error.isRetryable, failure.isRetryable);
            metadata = failure.cause.data.providerMetadata;
            assert.deepEqual(go.error.apiError.data.providerMetadata, metadata);
          }
          const execution = metadata.gateway.execution;
          assert.deepEqual([execution.requestedModelId, execution.canonicalModelId], ["mapped", "mapped"]);
          assert.deepEqual(execution.attempts.map((attempt: any) => [attempt.providerInstance, attempt.provider, attempt.modelId]), [
            ["anthropic", "anthropic", "backend-private"],
            ["openai", "openai", "backend-private"],
            ["compatible", "compatible-backend", "backend-private"],
          ].slice(0, Math.min(winner + 1, 3)));
          assert.deepEqual(execution.attempts.map((attempt: any) => attempt.outcome), winner < 3 ? [...Array(winner).fill("failed"), "selected"] : Array(3).fill("failed"));
          for (const [index, attempt] of execution.attempts.entries()) {
            if (index === winner) assert.equal(attempt.error, undefined);
            else {
              assert.equal(attempt.error.statusCode, index === 0 ? 503 : 502);
              assert.equal(attempt.error.type, index === 0 ? "api_error" : "server_error");
              assert.equal(attempt.error.message, index === 0 ? "provider-secret-response [REDACTED] backend-private" : "provider-secret-response");
            }
          }
          if (winner === 0) assertConsumerSecretsAbsent([go, metadata]);
          const candidates = [anthropic, openai, compatible];
          assert.deepEqual(candidates.map((candidate, index) => candidate.requests.length - counts[index]!), candidates.map((_, index) => index <= winner ? 2 : 0));
          for (const candidate of candidates.slice(0, winner + 1)) {
            assert.deepEqual(candidate.requests.at(-1)!.body, candidate.requests.at(-2)!.body);
            assert.equal(candidate.requests.at(-1)!.headers["x-ordinary"], "native-header");
            assert.equal(candidate.requests.at(-1)!.body.model, "backend-private");
            assert.equal(candidate.requests.at(-1)!.body.irrelevant, undefined);
          }
          const anthropicBody = anthropic.requests.at(-1)!.body;
          assert.equal(anthropicBody.container, undefined);
          assert.equal(anthropicBody.extension, undefined);
          assert.deepEqual((anthropicBody.tools as any[])[0].allowed_callers, []);
          assert.deepEqual((anthropicBody.messages as any[])[0].content[0].cache_control, { type: "ephemeral" });
          if (winner >= 1) {
            const body = openai.requests.at(-1)!.body;
            assert.equal(body.store, false);
            assert.equal(body.container, undefined);
            assert.equal(body.extension, undefined);
          }
          if (winner >= 2) {
            const body = compatible.requests.at(-1)!.body;
            assert.equal(body.user, "camel");
            assert.deepEqual(body.extension, nested);
            assert.equal((body.messages as any[])[0].sentiment, "positive");
            assert.equal(body.container, undefined);
            assert.equal(body.store, undefined);
          }
          assert.equal(JSON.stringify(options), original);
        }
      }
      for (const candidate of [anthropic, openai, compatible]) assert.deepEqual(candidate.violations, []);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => anthropic.stop(), () => openai.stop(), () => compatible.stop());
    }
  });
});

describe("authenticated Anthropic Gateway command", () => {
  for (const mode of ["access-token", "cloud-gateway"] as const) {
    it(`enforces ${mode} discovery policy without inference`, async () => {
      const fake = await FakeAnthropic.start(true);
      let gateway: GatewayProcess | undefined;
      try {
        const config = `providers:\n  anthropic-primary:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${fake.url}\n  openai-backup:\n    type: openai\n    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY\n    baseURL: ${fake.url}\nmodels:\n  grafana/assistant:\n    name: sk-ordinary-display\n    primary:\n      provider: anthropic-primary\n      model: configured-primary\n    fallback:\n      - provider: openai-backup\n        model: configured-backup\n    aliases:\n      - assistant\n`;
        gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, mode, config);
        const baseURL = gateway.baseURL;
        const headers: Record<string, string> = { Authorization: `Bearer ${TEST_TOKEN}` };
        const raw = await fetch(`${baseURL}/config`, { headers });
        if (mode === "cloud-gateway") {
          assert.equal(raw.status, 400);
          assert.equal((await raw.json()).error.message, "catalog discovery is unsupported for BYOK");
          await assert.rejects(gateway.client().getAvailableModels(), GatewayInvalidRequestError.isInstance);
          const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, mode: "discovery" });
          assert.equal(go.error?.statusCode, 400);
          assert.equal(fake.requests.length, 0);
          return;
        }
        assert.equal(raw.status, 200);
        const document = await raw.json();
        assert.deepEqual(document.models.map((row: { id: string }) => row.id), ["grafana/assistant"]);
        const configured = { aliases: ["assistant"], primary: { providerInstance: "anthropic-primary", provider: "anthropic", providerModelId: "configured-primary" }, fallbacks: [{ providerInstance: "openai-backup", provider: "openai", providerModelId: "configured-backup" }] };
        assert.deepEqual(document.models.map((row: { gateway: unknown }) => row.gateway), [configured]);
        const stock = await createGateway({ baseURL, apiKey: TEST_TOKEN }).getAvailableModels();
        assert.deepEqual(stock.models.map(row => row.id), ["grafana/assistant"]);
        assert.equal("gateway" in stock.models[0], false);
        const companion = await fetchConfiguredModels({ baseURL, headers });
        assert.deepEqual(companion, document);
        const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, mode: "discovery" });
        assert.equal(go.error, undefined);
        assert.deepEqual(go.models, document.models);
        assertDiscoverySecretsAbsent([document, companion, go], fake, ["integration-openai-key", "GATEWAY_TEST_OPENAI_KEY"]);
        assert.equal(fake.requests.length, 0);
        assert.deepEqual(fake.violations, []);
      } finally { await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop()); }
    });
  }
  it("serves the complete configured catalog above the former response cap without inference", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      const providerName = "compat" + '"'.repeat(2_000);
      const candidates = Array.from({ length: 8 }, (_, i) => ({ providerInstance: "compat", provider: providerName, providerModelId: `model-${i}` }));
      const routes = Array.from({ length: 40 }, (_, i) => ({ id: `public-${String(i).padStart(3, "0")}`, aliases: [`alias-${i}`] }));
      const config = `providers:\n  compat:\n    type: openai-compatible\n    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY\n    baseURL: ${fake.url}\n    providerName: '${providerName}'\nmodels:\n` + routes.map(route => `  ${route.id}:\n    name: Model\n    primary:\n      provider: compat\n      model: ${candidates[0].providerModelId}\n    fallback:\n${candidates.slice(1).map(candidate => `      - provider: compat\n        model: ${candidate.providerModelId}\n`).join("")}    aliases: [${route.aliases[0]}]\n`).join("");
      assert.ok(Buffer.byteLength(config) <= MODEL_CATALOG_MAX_BYTES);
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "access-token", config);
      const baseURL = gateway.baseURL;
      const headers = { Authorization: `Bearer ${TEST_TOKEN}` };
      const response = await fetch(`${baseURL}/config`, { headers });
      assert.equal(response.status, 200);
      const body = await response.text();
      assert.ok(Buffer.byteLength(body) > 1_048_576);
      const document = JSON.parse(body);
      assert.equal(document.models.length, routes.length);
      assert.deepEqual(document.models.map((model: { id: string }) => model.id), routes.map(route => route.id));
      for (const [i, model] of document.models.entries()) assert.deepEqual(model.gateway, { aliases: routes[i].aliases, primary: candidates[0], fallbacks: candidates.slice(1) });
      assert.deepEqual(await fetchConfiguredModels({ baseURL, headers }), document);
      const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, mode: "discovery" });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.models, document.models);
      assert.equal(fake.requests.length, 0);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop()); }
  });

  for (const family of ["anthropic", "openai"] as const) {
    it(`replays assembled ${family} reasoning through authenticated native requests in both clients`, async () => {
      const [fake,gateway] = family === "anthropic" ? await startGateway() : await startOpenAIGateway();
      const id=family === "anthropic" ? "assistant" : "openai";
      try {
        const first=streamText({model:gateway.client()(id),prompt:"wp17-reasoning",maxOutputTokens:64});
        const response=await first.response;
        assert.equal(await first.reasoningText,"private thought");
        const metadata=(await first.reasoning)[0].providerMetadata;
        assert.deepEqual(metadata,family === "anthropic" ? {anthropic:{signature:"end-signature"}} : {openai:{itemId:"rs_wp17",reasoningEncryptedContent:"final-encrypted"}});
        const second=streamText({model:gateway.client()(id),messages:[{role:"user",content:"wp17-reasoning"},...response.messages],maxOutputTokens:64});
        await second.consumeStream();
        assert.equal(fake.requests.length,2);
        const field=family === "anthropic" ? "messages" : "input";
        const native=fake.requests[1].body[field];
        assert.ok(JSON.stringify(native).includes(family === "anthropic" ? "end-signature" : "rs_wp17"));
        const go=await captureGoClient(goStreamTextBinaryPath,{baseURL:gateway.baseURL,serviceAccountToken:TEST_TOKEN,modelID:id,mode:"reasoning-replay",options:{prompt:[{role:"user",content:[{type:"text",text:"wp17-reasoning"}]}],maxOutputTokens:64}});
        assert.equal(go.error,undefined);
        assert.equal(fake.requests.length,4);
        assert.deepEqual(fake.requests[3].body[field],native);
        assert.deepEqual(fake.violations,[]);
      } finally {await gateway.stop();await fake.stop();}
    });
  }
  it("preserves authenticated Vercel and Go mapped behavior across ordered fallback", async () => {
    const token = TEST_TOKEN;
    const primary = await FakeAnthropic.start();
    const secondary = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      const yaml = anthropicFallbackConfig(primary.url, secondary.url, "backend-private");
      gateway = await GatewayProcess.start(binaryPath, primary.url, [], {}, "access-token", yaml);
      const base = { baseURL: gateway.baseURL, serviceAccountToken: token, modelID: "assistant" };
      const discovery = await captureGoClient(goClientBinaryPath, { ...base, mode: "discovery" });
      assert.equal(discovery.error, undefined);
      const client = gateway.client(token);
      const models = await client.getAvailableModels();
      assert.deepEqual(models.models.map(model => model.id).sort(), discovery.models.map((model: { id: string }) => model.id).sort());
      const denied = await captureGoClient(goClientBinaryPath, { ...base, serviceAccountToken: "glsa_invalid", mode: "generate", options: { prompt: [] } });
      assert.equal(denied.error?.statusCode, 401);
      assert.equal(primary.requests.length, 0);
      assert.equal(secondary.requests.length, 0);
      const call = { role: "assistant" as const, content: [{ type: "tool-call" as const, toolCallId: "private-call", toolName: "private-tool", input: { secret: "private-input" } }] };
      const result = { role: "tool" as const, content: [{ type: "tool-result" as const, toolCallId: "private-call", toolName: "private-tool", output: { type: "text" as const, value: "private-result" } }] };
      const mappedRequests: LanguageModelV4CallOptions[] = [
        { prompt: [], tools: [{ type: "function", name: "private-tool", inputSchema: { type: "object" } }] },
        { prompt: [], tools: [{ type: "provider", id: "anthropic.code_execution_20260120", name: "private-tool", args: {} }] },
        { prompt: [], providerOptions: { anthropic: { mcpServers: [{ type: "url", name: "echo", url: "https://mcp.example.test", authorizationToken: "fallback-mcp-secret" }] } } },
        ...(["none", "required"] as const).map(type => ({ prompt: [], toolChoice: { type } })),
        { prompt: [], toolChoice: { type: "tool", toolName: "private-tool" } },
        { prompt: [call] },
        { prompt: [call, result] },
        { prompt: [{ role: "user", content: [{ type: "file", data: { type: "text", text: "private-file" }, mediaType: "text/plain" }] }] },
        { prompt: [{ role: "user", content: [{ type: "text", text: "hello" }], providerOptions: { anthropic: { cacheControl: { type: "ephemeral" } } } }] },
        { prompt: [{ role: "user", content: [{ type: "text", text: "hello" }], providerOptions: { vendor: { flag: false } } }] },
      ];
      primary.failureStatus = 503;
      mappedRequests.push(
        { prompt: [{ role: "assistant", content: [{ type: "reasoning", text: "thought", providerOptions: { anthropic: { signature: "supplied-signature" } } }] }], reasoning: "high" },
        { prompt: [{ role: "assistant", content: [{ type: "reasoning-file", data: { type: "data", data: "" }, mediaType: "image/png" }] }] },
        { prompt: [{ role: "user", content: [{ type: "file", data: { type: "data", data: "" }, mediaType: "image/png", filename: "" }] }] },
        { prompt: [], headers: { "x-ordinary": "mapped-header" }, providerOptions: { irrelevant: { nested: { null: null, zero: 0, empty: "", array: [] } } } },
      );
      for (const mode of ["generate", "stream"] as const) {
        for (const input of mappedRequests) {
          const options: LanguageModelV4CallOptions = { ...input, maxOutputTokens: 64, prompt: [...input.prompt, { role: "user", content: [{ type: "text", text: "normal-stream" }] }] };
          const original = JSON.stringify(options);
          const counts: [number, number] = [primary.requests.length, secondary.requests.length];
          const go = await captureGoClient(goClientBinaryPath, { ...base, mode, options });
          await assertNativeOptionClientResults(go, client("assistant"), options, mode);
          assert.deepEqual([primary.requests.length - counts[0], secondary.requests.length - counts[1]], [2, 2]);
          assert.deepEqual(primary.requests.at(-1)!.body, secondary.requests.at(-1)!.body);
          assert.deepEqual(secondary.requests.at(-1)!.body, secondary.requests.at(-2)!.body);
          assert.equal(JSON.stringify(options), original);
          if (options.headers) assert.equal(secondary.requests.at(-1)!.headers["x-ordinary"], "mapped-header");
        }
      }
      secondary.failureStatus = undefined;
      secondary.functionTools = true;
      let executions = 0;
      const executeWeather = (input: unknown): string => {
        assert.deepEqual(input, { city: "Rio" });
        executions++;
        return "sunny";
      };
      for (const mode of ["generate", "stream"] as const) {
        for (const implementation of ["go", "vercel"] as const) {
          const counts: [number, number] = [primary.requests.length, secondary.requests.length];
          const invoke = async (options: LanguageModelV4CallOptions): Promise<any[]> => {
            if (implementation === "go") {
              const response = await captureGoClient(goClientBinaryPath, { ...base, mode, options });
              assert.equal(response.error, undefined);
              return mode === "generate" ? response.result.content : response.parts;
            }
            const model = client("assistant");
            return mode === "generate" ? (await model.doGenerate(options)).content : await collectGatewayStream((await model.doStream(options)).stream);
          };
          const options: LanguageModelV4CallOptions = { maxOutputTokens: 64, tools: [{ type: "function", name: "weather", inputSchema: { type: "object", properties: { city: { type: "string" } }, required: ["city"] } }], toolChoice: { type: "tool", toolName: "weather" }, prompt: [{ role: "user", content: [{ type: "text", text: "weather" }] }] };
          const first = await invoke(options);
          const calls = first.filter(part => part.type === "tool-call");
          assert.equal(calls.length, 1);
          const call = calls[0];
          assert.equal(call.toolName, "weather");
          const toolResult = executeWeather(JSON.parse(call.input));
          const final = await invoke({ ...options, toolChoice: { type: "auto" }, prompt: [...options.prompt,
            { role: "assistant", content: [{ type: "tool-call", toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input) }] },
            { role: "tool", content: [{ type: "tool-result", toolCallId: call.toolCallId, toolName: call.toolName, output: { type: "text", value: toolResult } }] }],
          });
          assert.equal(final.filter(part => part.type === (mode === "generate" ? "text" : "text-delta")).map(part => part.text ?? part.delta).join(""), "It is sunny.");
          assert.deepEqual([primary.requests.length - counts[0], secondary.requests.length - counts[1]], [2, 2], "continuation must restart at primary without executing the local tool again");
          assert.deepEqual(primary.requests.at(-1)!.body, secondary.requests.at(-1)!.body);
          assert.deepEqual((secondary.requests.at(-1)!.body.messages as any[])[2].content, [{ type: "tool_result", tool_use_id: call.toolCallId, content: [{ type: "text", text: "sunny" }] }]);
        }
      }
      assert.equal(executions, 4);
      secondary.functionTools = false;
      const textRequests: LanguageModelV4CallOptions[] = [
        { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }], providerOptions: { anthropic: {} } }] },
        { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }], providerOptions: { vendor: {} } }] },
      ];
      for (const mode of ["generate", "stream"] as const) {
        for (const options of textRequests) {
          const counts: [number, number] = [primary.requests.length, secondary.requests.length];
          const go = await captureGoClient(goClientBinaryPath, { ...base, mode, options });
          assert.equal(go.error, undefined);
          const model = client("assistant");
          const result = mode === "generate" ? await model.doGenerate(options) : await collectGatewayStream((await model.doStream(options)).stream);
          assert.ok(JSON.stringify(result).includes("hello from fake Anthropic"));
          assert.deepEqual([primary.requests.length - counts[0], secondary.requests.length - counts[1]], [2, 2]);
          assert.deepEqual(primary.requests.at(-1)?.body, secondary.requests.at(-1)?.body);
        }
      }
      for (const row of [
        { primary: undefined, secondary: undefined, count: 0, status: undefined },
        { primary: 503, secondary: undefined, count: 1, status: undefined },
        { primary: 400, secondary: undefined, count: 0, status: 424 },
        { primary: 503, secondary: 503, count: 1, status: 503 },
      ]) {
        primary.failureStatus = row.primary;
        secondary.failureStatus = row.secondary;
        for (const [mode, toolChoice] of [
          ["generate", undefined], ["stream", undefined],
          ["generate", { type: "auto" }], ["stream", { type: "auto" }],
        ] as const) {
          const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 32, toolChoice, tools: [{ type: "function", name: "lookup", inputSchema: {} }], reasoning: "high", providerOptions: { vendor: { flag: false } } };
          const requestCounts: [number, number] = [primary.requests.length, secondary.requests.length];
          const go = await captureGoClient(goClientBinaryPath, { ...base, mode, options });
          let result: unknown;
          let failure: any;
          try {
            const model = client("assistant");
            result = mode === "generate" ? await model.doGenerate(options) : await collectGatewayStream((await model.doStream(options)).stream);
          } catch (error) { failure = error; }
          assert.equal(go.error?.statusCode, row.status);
          assert.equal(failure?.statusCode, row.status);
          if (row.status === undefined) {
            assert.ok(JSON.stringify(result).includes("hello from fake Anthropic"));
            assert.ok(JSON.stringify(go).includes("hello from fake Anthropic"));
          } else { assert.equal(go.error.isRetryable, failure.isRetryable); }
          assert.equal(primary.requests.length - requestCounts[0], 2, "every client invocation restarts at primary");
          assert.equal(secondary.requests.length - requestCounts[1], row.count * 2);
          if (row.count) {
            assert.deepEqual(primary.requests.at(-1)?.body, secondary.requests.at(-1)?.body);
          }
          const tsMetadata = row.status === undefined ? (mode === "generate" ? (result as any).providerMetadata : (result as any[]).at(-1).providerMetadata) : failure.cause.data.providerMetadata;
          const goMetadata = row.status === undefined ? (mode === "generate" ? go.result.providerMetadata : go.parts.at(-1).providerMetadata) : go.error.apiError.data.providerMetadata;
          assert.deepEqual(goMetadata.gateway.execution, tsMetadata.gateway.execution);
          assert.equal(tsMetadata.gateway.execution.attempts.length, row.count + 1);
          assert.deepEqual(tsMetadata.gateway.execution.attempts.map((attempt: any) => attempt.outcome), row.status === undefined ? [...(row.count ? ["failed"] : []), "selected"] : Array(row.count + 1).fill("failed"));
          if (row.primary) {
            assert.equal(tsMetadata.gateway.execution.attempts[0].error.statusCode, row.primary);
            assert.equal(tsMetadata.gateway.execution.attempts[0].error.message, "provider-secret-response [REDACTED] backend-private");
            assert.ok(!JSON.stringify([result, failure, go]).includes(token));
          } else assertConsumerSecretsAbsent([result, failure, go], [token]);
          assertDiscoverySecretsAbsent([discovery, models], primary, [secondary.url, token]);
        }
      }
      assert.deepEqual(primary.violations, []);
      assert.deepEqual(secondary.violations, []);
      const metrics = await gateway.metrics();
      await gateway.stop();
      const logicalLogs = gateway.stderr.split("\n").filter(line => !line.includes('"event":"gateway_physical_attempt"')).join("\n");
      assertPrivateValuesAbsent([logicalLogs, metrics], primary, [secondary.url, "anthropic-secondary", token]);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => primary.stop(), () => secondary.stop());
    }
  });

  it("authenticates service accounts and continues native function calls for both clients and modes", async () => {
    const observer = await FakeAgentObservability.start();
    const invalidToken = "glsa_unknown_service_account_token";
    let resources: [FakeAnthropic, GatewayProcess] | undefined;
    try {
      resources = await startGateway([
        "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
        "--no-agento11y.tls",
      ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" }, "claude-sonnet-4-6");
      const [fake, gateway] = resources;
      fake.functionTools = true;
      const client = gateway.client();
      const tools = [{ type: "function" as const, name: "weather", inputSchema: { type: "object" as const, properties: { city: { type: "string" as const } }, required: ["city"] }, strict: false, inputExamples: [{ input: { city: "Rio" } }] }];
      const prompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "Weather in Rio?" }] }];
      const toolChoice = { type: "tool" as const, toolName: "weather" };
      const options = { prompt, tools, toolChoice, maxOutputTokens: 64 };
      await assert.rejects(async () => gateway.client(invalidToken)("assistant").doGenerate(options), (error: any) => {
        assert.equal(error.statusCode, 401);
        return true;
      });
      assert.equal(fake.requests.length, 0, "an unknown credential must not reach the provider");
      let executions = 0;
      for (const mode of ["generate", "stream"] as const) {
        for (const implementation of ["vercel", "go"] as const) {
          const invoke = async (requestOptions: any): Promise<any[]> => {
            if (implementation === "go") {
              const result = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options: requestOptions });
              assert.equal(result.error, undefined);
              return mode === "generate" ? result.result.content : result.parts;
            }
            return mode === "generate" ? (await client("assistant").doGenerate(requestOptions)).content : await collectGatewayStream((await client("assistant").doStream(requestOptions)).stream);
          };
          const first = await invoke(options);
          const call = first.find(part => part.type === "tool-call");
          assert.ok(call, `${implementation} ${mode}: ${JSON.stringify(first)}`);
          assert.equal(call.toolCallId, "call-weather");
          assert.equal(call.toolName, "weather");
          assert.deepEqual(JSON.parse(call.input), { city: "Rio" });
          if (mode === "stream") {
            assert.deepEqual(first.filter(part => part.type.startsWith("tool-")).map(part => part.type), ["tool-input-start", "tool-input-delta", "tool-input-delta", "tool-input-end", "tool-call"]);
            assert.deepEqual(first.filter(part => part.type === "tool-input-delta").map(part => part.delta), ['{"city":', '"Rio"}']);
          }
          executions++;
          const final = await invoke({ ...options, prompt: [...prompt,
            { role: "assistant", content: [{ type: "tool-call", toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input) }] },
            { role: "tool", content: [{ type: "tool-result", toolCallId: call.toolCallId, toolName: call.toolName, output: { type: "text", value: "sunny" } }] }], toolChoice: { type: "auto" } });
          assert.equal(final.filter(part => part.type === (mode === "generate" ? "text" : "text-delta")).map(part => part.text ?? part.delta).join(""), "It is sunny.");
          const native = fake.requests.at(-2)!.body as any;
          assert.deepEqual(native.tools[0], { name: "weather", input_schema: tools[0].inputSchema, strict: false, input_examples: [{ city: "Rio" }], ...(mode === "stream" ? { eager_input_streaming: true } : {}) });
          assert.equal(native.tool_choice.name, "weather");
          assert.equal(native.stream === true, mode === "stream");
          const continuation = fake.requests.at(-1)!.body as any;
          assert.deepEqual(continuation.messages[1].content, [{ type: "tool_use", id: "call-weather", name: "weather", input: { city: "Rio" } }]);
          assert.deepEqual(continuation.messages[2].content, [{ type: "tool_result", tool_use_id: "call-weather", content: [{ type: "text", text: "sunny" }] }]);
        }
      }
      assert.equal(executions, 4);
      assert.equal(fake.requests.length, 8);
      assert.deepEqual(fake.violations, []);
      fake.failureStatus = 500;
      await assert.rejects(async () => client("assistant").doGenerate(options), (error: any) => error.statusCode === 502);
      await observer.waitForGenerations(9);
      const metrics = await gateway.metrics();
      await gateway.stop();
      assert.equal(observer.generations.length, 9, "each unary or streaming invocation finalizes one independent generation");
      assert.deepEqual(observer.violations, []);
      const completed = observer.generations.slice(0, 8);
      const unary = completed.slice(0, 4);
      const streaming = completed.slice(4);
      assert.ok(unary.every(generation => generation.call_error === undefined));
      assert.deepEqual(unary.map(generation => generation.stop_reason).sort(), ["stop", "stop", "tool-calls", "tool-calls"]);
      assert.deepEqual(streaming.map(generation => generation.stop_reason).sort(), ["stop", "stop", "tool-calls", "tool-calls"]);
      // Streaming output is complete before request-context finalization. Until
      // that lifecycle is decoupled, the exporter may additionally classify the
      // completed stream as timed out; public output and usage remain canonical.
      assert.ok(streaming.every(generation => generation.call_error === undefined || generation.call_error === "timeout"));
      assert.equal(new Set(observer.generations.map(generation => generation.id)).size, 9);
      for (const generation of observer.generations) {
        assert.deepEqual(generation.model, { provider: "grafana", name: "grafana/assistant" });
        assert.equal(typeof (generation.metadata as Record<string, unknown>)["gateway.correlation_id"], "string");
      }
      for (const generation of completed) {
        assert.equal((generation.usage as Record<string, unknown>).input_tokens, "2");
        assert.equal((generation.usage as Record<string, unknown>).output_tokens, "3");
      }
      assert.equal(observer.generations.filter(generation => generation.call_error === "server_error").length, 1);
      assertPrivateValuesAbsent([observer.generations, gateway.stderr, metrics], fake, [
        observer.url, invalidToken, "integration-agento11y-key", "call-weather", "weather", "Rio", "sunny", "claude-sonnet-4-6",
      ]);
    } finally {
      await settleCleanup(...(resources ? [() => resources![1].stop(), () => resources![0].stop()] : []), () => observer.stop());
    }
  });

  for (const mcpEnabled of [false, true]) it(`routes authenticated Anthropic provider tools ${mcpEnabled ? "with MCP" : "without MCP"} and continuation through both clients`, async () => {
    const observer = await FakeAgentObservability.start();
    let resources: [FakeAnthropic, GatewayProcess] | undefined;
    try {
      resources = await startGateway([
        "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
        "--no-agento11y.tls",
      ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" }, "claude-sonnet-4-6");
      const [fake, gateway] = resources;
      fake.providerTools = true;
      const token = "mcp-private-token";
      const url = "https://mcp.example.test/tools";
      const providerOptions = mcpEnabled ? { anthropic: { mcpServers: [{ type: "url", name: "echo", url, authorizationToken: token, toolConfiguration: { enabled: false, allowedTools: [] } }] } } : undefined;
      const tools = [{ type: "provider" as const, id: "anthropic.code_execution_20260120" as const, name: "python", args: {} }];
      const prompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "Use tools" }] }];
      const client = gateway.client();
      for (const mode of ["generate", "stream"] as const) {
        for (const implementation of ["vercel", "go"] as const) {
          const invoke = async (messages: LanguageModelV4CallOptions["prompt"]): Promise<any[]> => {
            const options = { prompt: messages, tools, providerOptions: { anthropic: { disableParallelToolUse: true, ...(mcpEnabled ? providerOptions?.anthropic : {}) } } };
            if (implementation === "go") {
              const result = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
              assert.equal(result.error, undefined);
              return mode === "generate" ? result.result.content : result.parts;
            }
            return mode === "generate" ? (await client("assistant").doGenerate(options)).content : await collectGatewayStream((await client("assistant").doStream(options)).stream);
          };
          const first = await invoke(prompt);
          const calls = first.filter(part => part.type === "tool-call");
          const results = first.filter(part => part.type === "tool-result");
          assert.deepEqual(calls.map(part => part.toolName), mcpEnabled ? ["python", "echo"] : ["python"]);
          assert.deepEqual(results.map(part => part.toolName), mcpEnabled ? ["python", "echo"] : ["python"]);
          assert.ok(calls.every(part => part.providerExecuted === true));
          assert.deepEqual(calls[0].providerMetadata, { anthropic: { caller: { type: "direct" } } });
          if (mcpEnabled) {
            assert.equal(calls[1].dynamic, true);
            assert.deepEqual(calls[1].providerMetadata, { anthropic: { type: "mcp-tool-use", serverName: "echo" } });
            assert.deepEqual(results[1].providerMetadata, calls[1].providerMetadata);
          }
          const nativeRequest = fake.requests.at(-1)!;
          const native = nativeRequest.body as any;
          assert.equal(singleHeader(nativeRequest.headers["anthropic-beta"])?.includes("mcp-client-2025-04-04") ?? false, mcpEnabled);
          assert.deepEqual(native.tools, [{ type: "code_execution_20260120", name: "code_execution" }]);
          assert.equal(native.max_tokens, 128000);
          assert.equal(native.tool_choice?.disable_parallel_tool_use, true);
          assert.deepEqual(native.mcp_servers, mcpEnabled ? [{ type: "url", name: "echo", url, authorization_token: token, tool_configuration: { enabled: false, allowed_tools: [] } }] : undefined);
          const history = calls.flatMap((call, index) => [
            { type: "tool-call" as const, toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input), providerExecuted: true, ...(call.providerMetadata && { providerOptions: call.providerMetadata }) },
            { type: "tool-result" as const, toolCallId: results[index].toolCallId, toolName: results[index].toolName, output: { type: "json" as const, value: results[index].result }, ...(results[index].providerMetadata && { providerOptions: results[index].providerMetadata }) },
          ]);
          const final = await invoke([...prompt, { role: "assistant", content: history }]);
          assert.equal(final.filter(part => part.type === (mode === "generate" ? "text" : "text-delta")).map(part => part.text ?? part.delta).join(""), "Hosted tools finished.");
          const continuation = fake.requests.at(-1)!.body as any;
          assert.deepEqual(continuation.messages[1].content.map((part: any) => part.type), mcpEnabled ? ["server_tool_use", "code_execution_tool_result", "mcp_tool_use", "mcp_tool_result"] : ["server_tool_use", "code_execution_tool_result"]);
          assert.equal(continuation.messages[1].content[0].name, "code_execution");
          assert.deepEqual(continuation.messages[1].content[0].caller, { type: "direct" });
          assert.equal(continuation.tool_choice?.disable_parallel_tool_use, true);
          if (mcpEnabled) assert.equal(continuation.messages[1].content[2].server_name, "echo");
          assert.ok(!JSON.stringify([first, final]).includes(token));
          assert.ok(!JSON.stringify([first, final]).includes(url));
        }
      }
      assert.equal(fake.requests.length, 8);
      if (mcpEnabled) {
        for (const invalidOptions of [
          { prompt, tools, providerOptions: { anthropic: { mcpServers: [{ type: "url", name: "echo", url: "http://mcp.example.test", authorizationToken: "invalid-private-token" }] } }, maxOutputTokens: 64 },
          { prompt: [...prompt, { role: "assistant" as const, content: [{ type: "tool-call" as const, toolCallId: "call-mcp", toolName: "echo", input: {}, providerExecuted: true, providerOptions: { anthropic: { type: "mcp-tool-use", serverName: "not-configured" } } }] }], tools, providerOptions, maxOutputTokens: 64 },
        ]) {
          for (const mode of ["generate", "stream"] as const) {
            const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options: invalidOptions });
            assert.equal(go.error?.statusCode, 400);
            assert.equal(go.error?.code, "invalid_request");
            assert.equal(go.parts, undefined);
            await assert.rejects(async () => {
              if (mode === "generate") await client("assistant").doGenerate(invalidOptions);
              else await client("assistant").doStream(invalidOptions);
            }, (error: any) => error.statusCode === 400 && error.message === "invalid request");
            assert.equal(fake.requests.length, 8, "invalid MCP settings must fail before native invocation");
          }
        }
      }
      assert.deepEqual(fake.violations, []);
      const expectedGenerations = mcpEnabled ? 16 : 8;
      await observer.waitForGenerations(expectedGenerations);
      assert.equal(observer.generations.length, expectedGenerations);
      for (const generation of observer.generations) {
        assert.deepEqual(generation.model, { provider: "grafana", name: "grafana/assistant" });
      }
      const metrics = await gateway.metrics();
      await gateway.stop();
      assertPrivateValuesAbsent([gateway.stderr, metrics, observer.generations], fake, [token, url, "call-code", "call-mcp", "python", "echo", "code_execution", "integration-agento11y-key"]);
    } finally {
      await settleCleanup(...(resources ? [() => resources![1].stop(), () => resources![0].stop()] : []), () => observer.stop());
    }
  });

  it("preserves non-direct caller IDs through both clients and native continuation", async () => {
    const [fake, gateway] = await startGateway([], {}, "claude-sonnet-4-6");
    fake.providerToolCaller = true;
    try {
      const tools = [{ type: "function" as const, name: "execute", inputSchema: { type: "object" as const } }];
      const prompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "Use a tool" }] }];
      for (const mode of ["generate", "stream"] as const) {
        for (const implementation of ["vercel", "go"] as const) {
          const invoke = async (messages: LanguageModelV4CallOptions["prompt"]): Promise<any[]> => {
            const options = { prompt: messages, tools };
            if (implementation === "go") {
              const captured = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
              assert.equal(captured.error, undefined);
              return mode === "generate" ? captured.result.content : captured.parts;
            }
            return mode === "generate" ? (await gateway.client()("assistant").doGenerate(options)).content : await collectGatewayStream((await gateway.client()("assistant").doStream(options)).stream);
          };
          const first = await invoke(prompt);
          const call = first.find(part => part.type === "tool-call");
          assert.ok(call);
          assert.deepEqual(call.providerMetadata, { anthropic: { caller: { type: "code_execution_20260120", toolId: "call-parent" } } });
          const historyCall = { type: "tool-call" as const, toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input), providerOptions: call.providerMetadata };
          const historyResult = { type: "tool-result" as const, toolCallId: call.toolCallId, toolName: call.toolName, output: { type: "text" as const, value: "done" } };
          const final = await invoke([...prompt, { role: "assistant", content: [historyCall] }, { role: "tool", content: [historyResult] }]);
          assert.equal(final.filter(part => part.type === (mode === "generate" ? "text" : "text-delta")).map(part => part.text ?? part.delta).join(""), "Hosted tools finished.");
          const continuation = fake.requests.at(-1)!.body as any;
          assert.deepEqual(continuation.messages[1].content[0].caller, { type: "code_execution_20260120", tool_id: "call-parent" });
          assert.equal(continuation.messages[2].content[0].type, "tool_result");
        }
      }
      assert.equal(fake.requests.length, 8);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  for (const failExecution of [false, true]) {
    it(`preserves automatic streaming native history after ${failExecution ? "failed" : "successful"} local execution`, async () => {
      const [fake, gateway] = await startGateway([], {}, "claude-sonnet-4-6");
      fake.functionTools = true;
      try {
        const executions: Array<{ city: string; toolCallId: string }> = [];
        const executionError = new Error("weather unavailable");
        const errors: unknown[] = [];
        const result = streamText({
          model: gateway.client()("assistant"),
          prompt: "Weather in Rio?",
          tools: {
            weather: tool({
              inputSchema: jsonSchema<{ city: string }>({ type: "object", properties: { city: { type: "string" } }, required: ["city"] }),
              execute: async ({ city }, { toolCallId }) => {
                executions.push({ city, toolCallId });
                if (failExecution) throw executionError;
                return "sunny";
              },
            }),
          },
          prepareStep: ({ stepNumber }) => ({ toolChoice: stepNumber === 0 ? "required" : "none" }),
          stopWhen: isStepCount(2),
          maxRetries: 0,
          abortSignal: AbortSignal.timeout(10_000),
          onError: ({ error }) => { errors.push(error); },
        });
        const parts = [];
        for await (const part of result.fullStream) parts.push(part);
        assert.deepEqual(errors, []);
        assert.deepEqual(executions, [{ city: "Rio", toolCallId: "call-weather" }]);
        assert.equal(await result.text, "It is sunny.");
        assert.equal(await result.finishReason, "stop");
        assert.deepEqual((await result.steps).map(step => step.finishReason), ["tool-calls", "stop"]);
        if (failExecution) {
          const error = parts.find(part => part.type === "tool-error");
          assert.equal(error?.toolCallId, "call-weather");
          assert.equal(error?.error, executionError);
        } else {
          assert.ok(parts.some(part => part.type === "tool-result" && part.toolCallId === "call-weather" && part.output === "sunny"));
        }
        assert.equal(fake.requests.length, 2);
        assert.ok(fake.requests.every(request => request.body.stream === true));
        assert.deepEqual(fake.requests[0]!.body.tool_choice, { type: "any" });
        const continuation = fake.requests[1]!.body;
        assert.deepEqual(continuation.tools, fake.requests[0]!.body.tools);
        assert.deepEqual(continuation.tool_choice, { type: "none" });
        assert.deepEqual(continuation.messages, [
          { role: "user", content: [{ type: "text", text: "Weather in Rio?" }] },
          { role: "assistant", content: [{ type: "tool_use", id: "call-weather", name: "weather", input: { city: "Rio" } }] },
          { role: "user", content: [{ type: "tool_result", tool_use_id: "call-weather", ...(failExecution ? { is_error: true } : {}), content: [{ type: "text", text: failExecution ? String(executionError) : "sunny" }] }] },
        ]);
        assert.deepEqual(fake.violations, []);
      } finally {
        await settleCleanup(() => gateway.stop(), () => fake.stop());
      }
    });
  }

  it("protects configured keys from unused accounts and the exporter in native summaries", async () => {
    const fake = await FakeAnthropic.start();
    const observer = await FakeAgentObservability.start();
    let gateway: GatewayProcess | undefined;
    try {
      const yaml = anthropicConfig(fake.url).replace("models:", "  unused:\n    type: openai\n    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY\nmodels:");
      gateway = await GatewayProcess.start(binaryPath, fake.url, [
        "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
        "--no-agento11y.tls",
      ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" }, "access-token", yaml);
      fake.failureStatus = 503;
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "configured-key-summary" }] }], maxOutputTokens: 32 };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
        let ts: any;
        try {
          const model = gateway.client()("assistant");
          await (mode === "generate" ? model.doGenerate(options) : model.doStream(options));
        } catch (error) { ts = error; }
        assert.ok(ts);
        const summary = ts.cause.data.providerMetadata.gateway.execution.attempts[0].error;
        assert.deepEqual(summary, { message: "[REDACTED] [REDACTED] [REDACTED] own-byok-key", type: "api_error", statusCode: 503 });
        assert.deepEqual(go.error.apiError.data.providerMetadata.gateway.execution.attempts[0].error, summary);
        assert.equal(ts.statusCode, 503);
        assert.equal(go.error.isRetryable, ts.isRetryable);
      }
      assert.equal(fake.requests.length, 4);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop(), () => observer.stop());
    }
  });

  it("maps the reachable Go public error matrix for unary and stream setup", async () => {
    const [fake, gateway] = await startGateway();
    const rows = [
      { upstream: 400, status: 424, category: "failed_dependency", code: "failed_dependency", retryable: false },
      { upstream: 429, status: 429, category: "rate_limit_exceeded", code: "rate_limit_exceeded", retryable: true },
      { upstream: 500, status: 502, category: "internal_server_error", code: "upstream_error", retryable: true },
      { upstream: 503, status: 503, category: "internal_server_error", code: "overloaded", retryable: true },
      { upstream: 408, status: 504, category: "internal_server_error", code: "timeout", retryable: true },
    ];
    try {
      for (const row of rows) {
        fake.failureStatus = row.upstream;
        for (const mode of ["generate", "stream"] as const) {
          const options = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "public-error-matrix" }] }], maxOutputTokens: 32 };
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, mode, modelID: "assistant", options });
          assert.deepEqual({ status: go.error?.statusCode, category: go.error?.category, code: go.error?.code, retryable: go.error?.isRetryable }, { status: row.status, category: row.category, code: row.code, retryable: row.retryable });
          let ts: any;
          try {
            const model = gateway.client()("assistant");
            await (mode === "generate" ? model.doGenerate(options) : model.doStream(options));
          } catch (error) { ts = error; }
          assert.ok(ts);
          assert.deepEqual({ status: go.error.statusCode, category: go.error.category, retryable: go.error.isRetryable }, { status: ts.statusCode, category: ts.type, retryable: ts.isRetryable });
          const overview = ts.cause.data.providerMetadata.gateway.execution;
          assert.deepEqual(go.error.apiError.data.providerMetadata.gateway.execution, overview);
          assert.deepEqual(overview.attempts[0].error, { message: "provider-secret-response [REDACTED] backend-private", type: "api_error", statusCode: row.upstream });
          assert.ok(!JSON.stringify([go, ts]).includes(TEST_TOKEN));
        }
      }
      assert.equal(fake.requests.length, rows.length * 4, "neither client nor service should retry model calls");
      const metrics = await gateway.metrics();
      await gateway.stop();
      assertPrivateValuesAbsent([gateway.stderr, metrics], fake);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("serves Go discovery, canonical/alias unary, streaming, cancellation, and public errors", async () => {
    const [fake, gateway] = await startGateway();
    const base = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN };
    try {
      const discovery = await captureGoClient(goClientBinaryPath, { ...base, mode: "discovery" });
      assert.equal(discovery.error, undefined);
      assert.deepEqual(discovery.models.map((model: { id: string }) => model.id), ["grafana/assistant"]);
      for (const modelID of ["assistant", "grafana/assistant"]) {
        const result = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", modelID, options: { prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }], maxOutputTokens: 32, temperature: 0.2 } });
        assert.equal(result.error, undefined);
        assert.deepEqual(result.result.content, [{ type: "text", text: "hello from fake Anthropic" }]);
        assert.equal(result.result.response.modelId, undefined);
        assertConsumerSecretsAbsent(result);
        assert.deepEqual(result.result.response.body.response, { id: "msg_test", modelId: "backend-private" });
      }
      const stream = await captureGoClient(goClientBinaryPath, { ...base, mode: "stream", modelID: "assistant", options: { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 32 } });
      assert.equal(stream.error, undefined);
      assert.equal(stream.parts[0].type, "stream-start");
      assert.equal(stream.parts.at(-1).type, "finish");
      assert.ok(stream.parts.filter((part: { type: string }) => part.type === "text-delta").map((part: { delta: string }) => part.delta).join("").includes("hello from fake Anthropic stream"));
      const abort = await captureGoClient(goClientBinaryPath, { ...base, mode: "stream", modelID: "assistant", abortAfterParts: 1, options: { prompt: [{ role: "user", content: [{ type: "text", text: "silent-abort" }] }], maxOutputTokens: 32 } });
      assert.equal(abort.error, undefined); assert.equal(abort.parts[0].type, "stream-start");
      assert.ok(abort.parts.every((part: { type: string }) => part.type !== "error"));
      await fake.waitForCancellation("silent-abort");
      const missing = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", modelID: "missing", options: { prompt: [] } });
      assert.equal(missing.error.category, "model_not_found"); assert.equal(missing.error.statusCode, 404);
      const invalid = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", modelID: "assistant", options: { prompt: [], headers: { authorization: "Bearer caller-controlled" } } });
      assert.equal(invalid.error.message, "grafana: reserved authentication header"); assert.equal(invalid.error.statusCode, undefined);
      const unauthorized = await captureGoClient(goClientBinaryPath, { ...base, serviceAccountToken: "glsa_invalid-token", mode: "discovery" });
      assert.equal(unauthorized.error.statusCode, 401);
      assert.deepEqual(fake.violations, []); assert.equal(await gateway.ready(), true);
      const metrics = await gateway.metrics();
      await gateway.stop();
      assertDiscoverySecretsAbsent(discovery, fake);
      assertConsumerSecretsAbsent([stream, abort]);
      assert.equal(stream.parts.find((part: any) => part.type === "response-metadata").modelId, "backend-private");
      assertPrivateValuesAbsent([missing, invalid, unauthorized, metrics, gateway.stderr], fake, ["glsa_invalid-token"]);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("returns unary outputs above the former response limits to both clients", async () => {
    const [fake, gateway] = await startGateway();
    const options = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "large-output" }] }], maxOutputTokens: 32 };
    try {
      const vercel = await gateway.client()("assistant").doGenerate(options);
      assert.deepEqual(vercel.content, [{ type: "text", text: largeText }]);
      assert.equal((vercel.usage.raw as { native_padding?: string }).native_padding, largeUsagePadding);
      const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, mode: "generate", modelID: "assistant", options });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.result.content, [{ type: "text", text: largeText }]);
      assert.equal(go.result.usage.raw.native_padding, largeUsagePadding);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("streams frames, raw events and raw usage above the former frame limit to both clients", async () => {
    const [fake, gateway] = await startGateway();
    const options = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "large-output" }] }], maxOutputTokens: 32, includeRawChunks: true };
    const assertLargeStream = (parts: Array<Record<string, any>>) => {
      assert.equal(parts.filter((part) => part.type === "text-delta").map((part) => part.delta).join(""), largeDelta);
      assert.ok(parts.some((part) => part.type === "raw" && JSON.stringify(part.rawValue).includes(largeDelta)));
      const finish = parts.find((part) => part.type === "finish");
      assert.equal(finish?.usage.raw.native_padding, largeUsagePadding);
      assert.ok(parts.every((part) => part.type !== "error"));
    };
    try {
      const result = await gateway.client()("assistant").doStream(options);
      assertLargeStream(await collectGatewayStream(result.stream));
      const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, mode: "stream", modelID: "assistant", options });
      assert.equal(go.error, undefined);
      assertLargeStream(go.parts);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("streams a provider response above 16 MiB in total to both clients", async () => {
    const [fake, gateway] = await startGateway();
    const options = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "long-output" }] }], maxOutputTokens: 32 };
    const expected = longDelta.repeat(longDeltaCount);
    const assertLongStream = (parts: Array<Record<string, any>>) => {
      const text = parts.filter((part) => part.type === "text-delta").map((part) => part.delta).join("");
      assert.equal(text.length, expected.length);
      assert.ok(text === expected, "streamed text differs from the provider deltas");
      assert.equal(parts.find((part) => part.type === "finish")?.finishReason.unified, "stop");
      assert.ok(parts.every((part) => part.type !== "error"));
    };
    try {
      const result = await gateway.client()("assistant").doStream(options);
      assertLongStream(await collectGatewayStream(result.stream));
      const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, mode: "stream", modelID: "assistant", options });
      assert.equal(go.error, undefined);
      assertLongStream(go.parts);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("accepts requests above the former body bound and leaves larger ones to the host", async () => {
    const [fake, gateway] = await startGateway();
    const base = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant" };
    const fileData = (bytes: number) => Buffer.alloc(bytes, 0x89).toString("base64");
    const fileOptions = (data: string) => ({
      prompt: [{ role: "user" as const, content: [
        { type: "text" as const, text: "normal-unary" },
        { type: "file" as const, data: { type: "data" as const, data }, mediaType: "image/png" },
      ] }],
    });
    try {
      const data = fileData(3 << 19);
      const accepted = fileOptions(data);
      assert.ok(JSON.stringify(accepted).length > 2 << 20);
      const vercel = await gateway.client()("assistant").doGenerate(accepted);
      assert.ok(JSON.stringify(vercel.content).includes("hello from fake Anthropic"));
      const go = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", options: accepted });
      assert.equal(go.error, undefined);
      for (const request of fake.requests.slice(-2)) assert.equal((request.body as any).messages[0].content[1].source.data, data);

      const oversized = fileOptions(fileData(13 << 20));
      assert.ok(JSON.stringify(oversized).length > 16 << 20);
      const before = fake.requests.length;
      const rejected = await gateway.client()("assistant").doGenerate(oversized).then(() => undefined, (error: unknown) => error as { statusCode?: number; responseBody?: string });
      assert.notEqual(rejected, undefined);
      assert.ok(rejected!.statusCode! >= 400);
      assert.ok(!String(rejected!.responseBody).includes("invalid_request_error"));
      const goRejected = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", options: oversized });
      assert.notEqual(goRejected.error, undefined);
      assert.ok(goRejected.error.statusCode >= 400);
      assert.equal(fake.requests.length, before);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("maps file inputs and file-result continuation through authenticated native calls", async () => {
    const [fake, gateway] = await startGateway();
    const client = gateway.client();
    const base = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant" };
    try {
      const prompt: LanguageModelV4CallOptions["prompt"] = [{
        role: "user",
        content: [
          { type: "text", text: "normal-stream" },
          { type: "file", data: { type: "data", data: "AQID" }, mediaType: "image/png", filename: "" },
          { type: "file", data: { type: "text", text: "" }, mediaType: "text/plain", filename: "" },
          { type: "file", data: { type: "url", url: new URL("https://example.test/doc.pdf") }, mediaType: "application/pdf" },
          { type: "file", data: { type: "reference", reference: { anthropic: "file-1" } }, mediaType: "application/pdf" },
          { type: "file", data: { type: "text", text: "inline document" }, mediaType: "application/pdf", filename: "notes.txt" },
        ],
      }];
      for (const mode of ["generate", "stream"] as const) {
        const options = { prompt };
        const ts = mode === "generate"
          ? (await client("assistant").doGenerate(options)).content
          : await collectGatewayStream((await client("assistant").doStream(options)).stream);
        const go = await captureGoClient(goClientBinaryPath, { ...base, mode, options: JSON.parse(JSON.stringify(options)) });
        assert.equal(go.error, undefined);
        assert.ok(JSON.stringify(ts).includes("hello from fake Anthropic"));
        assert.ok(JSON.stringify(mode === "generate" ? go.result.content : go.parts).includes("hello from fake Anthropic"));
        const first = fake.requests.at(-2)!.body as any;
        const second = fake.requests.at(-1)!.body as any;
        assert.deepEqual(second, first);
        const content = first.messages[0].content;
        assert.deepEqual(content[1].source, { type: "base64", media_type: "image/png", data: "AQID" });
        assert.deepEqual(content[2].source, { type: "text", media_type: "text/plain", data: "" });
        assert.equal(content[2].title, "");
        assert.deepEqual(content[3].source, { type: "url", url: "https://example.test/doc.pdf" });
        assert.deepEqual(content[4].source, { type: "file", file_id: "file-1" });
        assert.deepEqual(content[5].source, { type: "text", media_type: "text/plain", data: "inline document" });
        assert.equal(content[5].title, "notes.txt");
      }

      fake.functionTools = true;
      const fileResult: LanguageModelV4CallOptions = {
        prompt: [...prompt,
          { role: "assistant", content: [{ type: "tool-call", toolCallId: "call-weather", toolName: "weather", input: { city: "Rio" } }] },
          { role: "tool", content: [{ type: "tool-result", toolCallId: "call-weather", toolName: "weather", output: { type: "content", value: [
            { type: "text", text: "weather result" },
            { type: "file", filename: "", data: { type: "data", data: "BQY=" }, mediaType: "image/png" },
            { type: "file", data: { type: "url", url: new URL("https://example.test/result.png") }, mediaType: "image/png" },
            { type: "file", data: { type: "url", url: new URL("https://example.test/result.pdf") }, mediaType: "application/pdf" },
            { type: "file", data: { type: "data", data: "JVBERi0=" }, mediaType: "application/pdf" },
          ] } }] },
        ],
      };
      for (const mode of ["generate", "stream"] as const) {
        const ts = mode === "generate"
          ? (await client("assistant").doGenerate(fileResult)).content
          : await collectGatewayStream((await client("assistant").doStream(fileResult)).stream);
        const go = await captureGoClient(goClientBinaryPath, { ...base, mode, options: JSON.parse(JSON.stringify(fileResult)) });
        assert.equal(go.error, undefined);
        assert.ok(JSON.stringify(ts).includes("It is sunny."));
        assert.ok(JSON.stringify(mode === "generate" ? go.result.content : go.parts).includes("It is sunny."));
        const first = fake.requests.at(-2)!.body as any;
        const second = fake.requests.at(-1)!.body as any;
        assert.deepEqual(second, first);
        const result = first.messages.at(-1).content[0];
        assert.equal(result.type, "tool_result");
        assert.deepEqual(result.content[1].source, { type: "base64", media_type: "image/png", data: "BQY=" });
        assert.deepEqual(result.content[2].source, { type: "url", url: "https://example.test/result.png" });
        assert.deepEqual(result.content[3].source, { type: "url", url: "https://example.test/result.pdf" });
        assert.deepEqual(result.content[4].source, { type: "base64", media_type: "application/pdf", data: "JVBERi0=" });
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("exchanges an internal access policy token through the Go client before configured discovery", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "cloud-gateway");
      const cap = await gateway.credential({ kind: "access-policy", service: INTERNAL_SERVICE });
      const exchangeURL = `${gateway.url}/platformhost/exchange`;
      const result = await captureGoClient(goClientBinaryPath, { mode: "discovery", tokenExchange: { CAPToken: cap, Namespace: TEST_NAMESPACE, Audience: GATEWAY_AUDIENCE, BaseURL: gateway.apiRoot, TokenExchangeURL: exchangeURL } });
      assert.equal(result.error, undefined);
      assert.deepEqual(result.models.map((model: { id: string }) => model.id), ["grafana/assistant"]);
      assert.equal(fake.requests.length, 0);
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="configured"\} 1$/m);
      await gateway.stop();
      assertDiscoverySecretsAbsent(result, fake, [cap]);
      assertPrivateValuesAbsent([metrics, gateway.stderr], fake, [cap]);
      assert.ok(gateway.stderr.includes(`"caller_service":"${INTERNAL_SERVICE}"`));
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop());
    }
  });

  it("discovers and invokes every canonical and alias model ID", async () => {
    const [fake, gateway] = await startGateway();
    try {
      const rawDiscoveryResponse = await fetch(`${gateway.baseURL}/config`, {
        headers: { Authorization: `Bearer ${TEST_TOKEN}` },
      });
      assert.equal(rawDiscoveryResponse.status, 200);
      const rawDiscovery = await rawDiscoveryResponse.text();
      for (const privateValue of ["GATEWAY_TEST_ANTHROPIC_KEY", "integration-anthropic-key", fake.url]) {
        assert.ok(!rawDiscovery.includes(privateValue));
      }
      assert.deepEqual(JSON.parse(rawDiscovery).models[0].gateway, { aliases: ["assistant"], primary: { providerInstance: "anthropic-primary", provider: "anthropic", providerModelId: "backend-private" }, fallbacks: [] });
      const baseURL = gateway.baseURL;
      const companion = await fetchConfiguredModels({ baseURL, headers: { Authorization: `Bearer ${TEST_TOKEN}` } });
      assert.deepEqual(companion, JSON.parse(rawDiscovery));
      const go = await captureGoClient(goClientBinaryPath, { baseURL, serviceAccountToken: TEST_TOKEN, mode: "discovery" });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.models, companion.models);
      assert.equal(fake.requests.length, 0);
      const client = gateway.client();
      const metadata = await client.getAvailableModels();
      assert.deepEqual(metadata.models.map((model) => model.id), ["grafana/assistant"]);
      assert.equal("gateway" in metadata.models[0], false);
      for (const row of metadata.models) {
        assert.deepEqual(row.specification, {
          specificationVersion: "v4",
          provider: "grafana",
          modelId: row.id,
        });
      }
      for (const id of companion.models.flatMap(row => [row.id, ...(row.gateway?.aliases ?? [])])) {
        const result = await client(id).doGenerate({
          prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }],
          maxOutputTokens: 32,
          temperature: 0.2,
        });
        assert.deepEqual(result.content, [{ type: "text", text: "hello from fake Anthropic" }]);
      }
      const rawUnaryResponse = await rawProviderWireRequest(gateway.baseURL, "unary");
      assert.equal(rawUnaryResponse.status, 200);
      const rawUnary = await rawUnaryResponse.json() as Record<string, unknown>;
      assert.deepEqual(Object.keys(rawUnary).sort(), ["content", "finishReason", "providerMetadata", "response", "usage", "warnings"]);
      assert.deepEqual(rawUnary.response, { id: "msg_test", modelId: "backend-private" });

      assert.equal(fake.requests.length, 3);
      for (const request of fake.requests) {
        assert.equal(request.path, "/v1/messages");
        assert.equal(request.apiKey, "integration-anthropic-key");
        assert.equal(request.body.model, "backend-private");
        assert.equal(request.body.max_tokens, 32);
        assert.equal(request.body.temperature, 0.2);
        assert.deepEqual(request.body.messages, [{ role: "user", content: [{ type: "text", text: "unary" }] }]);
      }
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("streams normal finish and clean EOF while the command remains ready", async () => {
    const [fake, gateway] = await startGateway();
    try {
      const result = await gateway.client()("assistant").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 32,
      });
      const reader = result.stream.getReader();
      const parts: Array<{ type: string; delta?: string }> = [];
      for (;;) {
        const next = await reader.read();
        if (next.done) break;
        parts.push(next.value);
      }
      assert.equal(parts[0]?.type, "stream-start");
      assert.ok(parts.map((part) => part.type).includes("finish"));
      assert.ok(parts.filter((part) => part.type === "text-delta").map((part) => part.delta).join("")
        .includes("hello from fake Anthropic stream"));
      assert.equal(await gateway.ready(), true);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("cancels an established Anthropic stream when the client aborts", async () => {
    const [fake, gateway] = await startGateway();
    try {
      const result = await gateway.client()("assistant").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "silent-abort" }] }],
        maxOutputTokens: 32,
      });
      const reader = result.stream.getReader();
      const first = await reader.read();
      assert.equal(first.done, false);
      assert.equal(first.value?.type, "stream-start");
      await reader.cancel("test abort");
      await fake.waitForCancellation("silent-abort");
      assert.equal(await gateway.ready(), true);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("records one private-safe logical observation across traffic and shutdown", async () => {
    const observer = await FakeAgentObservability.start();
    let resources: [FakeAnthropic, GatewayProcess] | undefined;
    try {
      resources = await startGateway([
        "--agento11y.enabled",
        "--agento11y.protocol=http",
        `--agento11y.endpoint=${observer.url}`,
        "--no-agento11y.tls",
      ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" });
      const [fake, gateway] = resources;
      const fileParts = [
        { type: "file", filename: "private-filename", data: { type: "data", data: "cHJpdmF0ZS1ieXRlcw==" }, mediaType: "image/png" },
        { type: "file", data: { type: "url", url: new URL("https://cdn.example.test/private-url?token=private-query") }, mediaType: "application/pdf" },
        { type: "file", data: { type: "reference", reference: { anthropic: "private-reference" } }, mediaType: "application/pdf" },
        { type: "file", filename: "", data: { type: "text", text: "private-document-text" }, mediaType: "text/plain", providerOptions: { anthropic: { title: "private-file-title" } } },
      ] as const;

      const unary = await gateway.client()("assistant").doGenerate({
        prompt: [{ role: "user", content: [{ type: "text", text: "private-unary-input" }, ...fileParts] }],
        maxOutputTokens: 32,
      });
      assert.deepEqual(unary.content, [{ type: "text", text: "hello from fake Anthropic" }]);

      const streamed = await gateway.client()("assistant").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }, ...fileParts] }],
        maxOutputTokens: 32,
      });
      const streamParts = await collectGatewayStream(streamed.stream);
      assert.equal(streamParts[0]?.type, "stream-start");
      assert.deepEqual(streamParts.map((part) => part.type), [
        "stream-start", "response-metadata", "custom", "text-start", "text-delta", "text-end", "finish",
      ]);
      assert.deepEqual(streamParts[2], { type: "custom", kind: "anthropic.message_start", providerMetadata: { anthropic: { id: "msg_test", model: "backend-private", usage: { input_tokens: 2, output_tokens: 0 } } } });
      assert.equal(streamParts.filter((part) => part.type === "text-delta").map((part) => part.delta).join(""), "hello from fake Anthropic stream");

      const providerFailure = await rawProviderWireRequest(gateway.baseURL, "provider-error", "assistant", fileParts);
      assert.equal(providerFailure.status, 502);
      const failureBody = await providerFailure.json();
      assert.deepEqual(failureBody.error, { message: "upstream failure", type: "internal_server_error", param: null, code: "upstream_error" });
      assert.equal(failureBody.providerMetadata.gateway.execution.attempts[0].error.message, "provider-secret-response");

      const aborted = await gateway.client()("assistant").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "silent-abort" }, ...fileParts] }],
        maxOutputTokens: 32,
      });
      const abortReader = aborted.stream.getReader();
      const abortStart = await abortReader.read();
      assert.equal(abortStart.done, false);
      assert.equal(abortStart.value?.type, "stream-start");
      await abortReader.cancel("integration abort");
      await fake.waitForCancellation("silent-abort");

      const shuttingDown = await gateway.client()("assistant").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "silent-shutdown" }, ...fileParts] }],
        maxOutputTokens: 32,
      });
      const shutdownStart = await shuttingDown.stream.getReader().read();
      assert.equal(shutdownStart.done, false);
      assert.equal(shutdownStart.value?.type, "stream-start");

      await observer.waitForGenerations(4);
      const metrics = await gateway.metrics();
      const canonicalLabels = ['provider="grafana"', 'model="grafana/assistant"'];
      assert.equal(sumPrometheusSamples(metrics, "aisdk_model_requests_total", canonicalLabels), 4);
      assert.equal(sumPrometheusSamples(metrics, "aisdk_model_inflight_requests", canonicalLabels), 1);
      assert.ok(metrics.includes('operation="generate"'));
      assert.ok(metrics.includes('operation="stream"'));
      assert.ok(metrics.includes('status="success"'));
      assert.ok(metrics.includes('status="error"'));
      assert.ok(metrics.includes('status="canceled"'));
      assert.ok(!metrics.includes("grafana_ai_gateway_agento11y_export_failures_total{"));

      await gateway.stop();
      await fake.waitForCancellation("silent-shutdown");
      await observer.waitForGenerations(5);
      assert.ok(!gateway.stderr.includes('"@message":"agent observability export failed"'));
      assert.equal(fake.requests.length, 5);
      assert.deepEqual(fake.violations, []);
      assert.deepEqual(observer.violations, []);
      assert.equal(observer.generations.length, 5);
      const allowedMetadata = new Set([
        "gateway.caller_service", "gateway.correlation_id", "gateway.namespace", "gateway.caller_identity",
        "agento11y.sdk.content_capture_mode", "agento11y.sdk.name", "call_error",
      ]);
      for (const generation of observer.generations) {
        assert.deepEqual(generation.model, { provider: "grafana", name: "grafana/assistant" });
        assert.equal(generation.agent_name ?? "", "");
        assert.equal(generation.user_id ?? "", "");
        const metadata = generation.metadata as Record<string, unknown>;
        assert.equal(metadata["gateway.caller_service"], undefined);
        assert.equal(metadata["gateway.namespace"], "stacks-27038");
        assert.equal(typeof metadata["gateway.correlation_id"], "string");
        assert.match(metadata["gateway.caller_identity"] as string, /^service-account:\S+$/);
        assert.ok(Object.keys(metadata).every((key) => allowedMetadata.has(key)));
        assert.ok([undefined, "server_error", "canceled"].includes(metadata.call_error as string | undefined));
      }
      const surfaces = JSON.stringify({ metrics, logs: gateway.stderr, generations: observer.generations });
      for (const privateValue of [
        "integration-anthropic-key", "integration-agento11y-key", "GF_PLUGIN_AGENTO11Y_TOKEN",
        "backend-private", fake.url, observer.url, TEST_TOKEN, "private-unary-input",
        "hello from fake Anthropic", "provider-secret-response", "private-filename", "cHJpdmF0ZS1ieXRlcw==", "private-url", "private-query", "private-reference", "private-document-text", "private-file-title",
      ]) {
        assert.ok(!surfaces.includes(privateValue), `private value leaked: ${privateValue}`);
      }
    } finally {
      await settleCleanup(
        ...(resources == null ? [] : [() => resources![1].stop(), () => resources![0].stop()]),
        () => observer.stop(),
      );
    }
  });

  it("keeps real command traffic fail-open when Agent Observability is unavailable", async () => {
    const unavailablePort = await availablePort();
    const [fake, gateway] = await startGateway([
      "--agento11y.enabled",
      "--agento11y.protocol=http",
      `--agento11y.endpoint=http://127.0.0.1:${unavailablePort}`,
      "--no-agento11y.tls",
    ], { GF_PLUGIN_AGENTO11Y_TOKEN: "outage-agento11y-key" });
    try {
      const response = await rawProviderWireRequest(gateway.baseURL, "outage-private-input");
      assert.equal(response.status, 200);
      const body = await response.json() as Record<string, unknown>;
      assert.deepEqual(Object.keys(body).sort(), ["content", "finishReason", "providerMetadata", "response", "usage", "warnings"]);
      let metrics = "";
      await poll(async () => {
        metrics = await gateway.metrics();
        return metrics.includes('grafana_ai_gateway_agento11y_export_failures_total{class="transport"} 1');
      }, 30_000, "Agent Observability transport failure metric");
      assert.equal(await gateway.ready(), true);
      assert.equal(fake.requests.length, 1);
      for (const privateValue of [
        "outage-agento11y-key", "outage-private-input", "integration-anthropic-key",
        "backend-private", fake.url, TEST_TOKEN,
      ]) {
        assert.ok(!metrics.includes(privateValue));
        assert.ok(!gateway.stderr.includes(privateValue));
      }
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("accepts only platform credential shapes and rejects redirects and private telemetry", async () => {
    const redirectTarget = await FakeAnthropic.start();
    let resources: [FakeAnthropic, GatewayProcess] | undefined;
    try {
      resources = await startGateway();
      const [fake, gateway] = resources;
      const discovery = await fetch(`${gateway.baseURL}/config`, { headers: { Authorization: `Bearer ${TEST_TOKEN}` } });
      assert.equal(discovery.status, 200);
      assertDiscoverySecretsAbsent(await discovery.json(), fake);

      const duplicateHeaders = new Headers();
      duplicateHeaders.append("Authorization", `Bearer ${TEST_TOKEN}`);
      duplicateHeaders.append("X-Access-Token", TEST_TOKEN);
      assert.equal((await fetch(`${gateway.baseURL}/config`, { headers: duplicateHeaders })).status, 401);
      const serviceToken = await gateway.credential({ kind: "service", service: INTERNAL_SERVICE });
      assert.equal((await fetch(`${gateway.baseURL}/config`, { headers: { Authorization: `Bearer ${serviceToken}` } })).status, 401);
      assert.equal((await fetch(`${gateway.baseURL}/config`, { headers: { "X-Access-Token": serviceToken } })).status, 403);
      assert.equal((await fetch(`${gateway.baseURL}/config`)).status, 401);
      assert.equal(fake.requests.length, 0);

      fake.redirectTo = redirectTarget.url;
      let redirectError = "";
      try {
        await gateway.client()("assistant").doGenerate({
          prompt: [{ role: "user", content: [{ type: "text", text: "redirect" }] }],
          maxOutputTokens: 32,
        });
      } catch (error) {
        redirectError = String(error);
      }
      assert.notEqual(redirectError, "");
      assert.equal(redirectTarget.requests.length, 0);
      assert.deepEqual(fake.violations, []);

      const metrics = await gateway.metrics();
      assert.equal(await gateway.ready(), true);
      await gateway.stop();
      const logs = gateway.stderr;
      assert.deepEqual(processLifecycleEvents(logs), ["plugin_started", "plugin_stopped"]);
      for (const privateValue of [
        "integration-anthropic-key",
        "backend-private",
        fake.url,
        TEST_TOKEN,
        "authorization-is-ignored",
      ]) {
        assert.ok(!JSON.stringify(withoutConfiguredExecution(redirectError)).includes(privateValue));
        assert.ok(!metrics.includes(privateValue));
        assert.ok(!logs.includes(privateValue));
      }
    } finally {
      await settleCleanup(
        ...(resources == null ? [] : [() => resources![1].stop(), () => resources![0].stop()]),
        () => redirectTarget.stop(),
      );
    }
  });

  it("fails malformed scalar startup before readiness with a secret-safe reason", async () => {
    const fake = await FakeAnthropic.start();
    try {
      let failure = "";
      try {
        await GatewayProcess.start(binaryPath, fake.url, ["--agento11y-enabled=private-value"]);
      } catch (error) {
        failure = String(error);
      }
      assert.ok(failure.includes("gateway exited unsuccessfully"));
      assert.ok(failure.includes("gateway plugin failed to start"));
      assert.ok(failure.includes("GF_PLUGIN_AGENTO11Y_ENABLED has an invalid value"));
      assert.ok(!failure.includes("private-value"));
      assert.deepEqual(processLifecycleEvents(failure), []);
      assert.notEqual(GatewayProcess.lastFailedDirectory, undefined);
      assert.equal(existsSync(GatewayProcess.lastFailedDirectory!), false);
      for (const privateValue of ["integration-anthropic-key", "backend-private", fake.url, TEST_TOKEN]) {
        assert.ok(!failure.includes(privateValue));
      }
    } finally {
      await settleCleanup(() => fake.stop());
    }
  });

  it("uses only the built command path for service composition", () => {
    const source = readFileSync(import.meta.filename, "utf8");
    const imports = source.split("\n").filter((line) => line.startsWith("import ")).join("\n");
    assert.ok(source.includes('spawn(hostBinaryPath, ["--plugin", binary'));
    assert.doesNotMatch(imports, /pkg\/internal/);
    assert.doesNotMatch(imports, /providerwire|gateway\/catalog/);
  });

});

describe("Cloud BYOK attempt overviews (test-signed identities, dummy keys, fake native providers)", () => {
  const FIRST = "byok-account-first";
  const SECOND = "byok-account-second";
  const UNUSED = "byok-unused-provider-key";
  const scenarios: Array<{ name: string; keys: string[]; failures: Record<string, number>; status?: number; attempts: Array<[string, "selected" | "failed", number?]> }> = [
    { name: "direct success", keys: [FIRST], failures: {}, attempts: [[FIRST, "selected"]] },
    { name: "direct failure", keys: [FIRST], failures: { [FIRST]: 401 }, status: 424, attempts: [[FIRST, "failed", 401]] },
    { name: "failed then selected", keys: [FIRST, SECOND], failures: { [FIRST]: 503 }, attempts: [[FIRST, "failed", 503], [SECOND, "selected"]] },
    { name: "noneligible", keys: [FIRST, SECOND], failures: { [FIRST]: 401 }, status: 424, attempts: [[FIRST, "failed", 401]] },
    { name: "exhausted", keys: [FIRST, SECOND], failures: { [FIRST]: 503, [SECOND]: 503 }, status: 503, attempts: [[FIRST, "failed", 503], [SECOND, "failed", 503]] },
  ];

  for (const name of ["anthropic", "openai"] as const) {
    it(`exposes ordered ${name} account attempts through both clients`, async () => {
      const resources = await startBYOKAttemptGateway(name);
      try {
        const { native, gateway, modelID } = resources;
        native.accountKeys = [FIRST, SECOND];
        for (const scenario of scenarios) {
          native.keyFailures = new Map(Object.entries(scenario.failures));
          const expected = {
            requestedModelId: modelID,
            attempts: scenario.attempts.map(([key, outcome, status]) => ({
              provider: name, modelId: native.backendModel, outcome,
              ...(status === undefined ? {} : { error: { message: `account failure ${key}`, type: accountFailureType(status), statusCode: status } }),
            })),
          };
          for (const mode of ["generate", "stream"] as const) {
            for (const language of ["go", "typescript"] as const) {
              const label = `${name} ${scenario.name} ${language} ${mode}`;
              const before = resources.keys().length;
              const metadata = await byokMetadata(gateway, language, mode, modelID, byokOptions(name, scenario.keys), scenario.status);
              assert.deepEqual(metadata?.gateway?.execution, expected, label);
              assert.deepEqual(resources.keys().slice(before), scenario.attempts.map(([key]) => key), label);
              const encoded = JSON.stringify(metadata);
              for (const absent of ['"canonicalModelId"', '"providerInstance"', UNUSED]) assert.ok(!encoded.includes(absent), `${label}: ${absent}`);
            }
          }
        }
        assert.deepEqual(native.violations, []);
        await gateway.stop();
        assertCloudPrivateValuesAbsent(gateway.stderr, [FIRST, SECOND, UNUSED]);
      } finally {
        await resources.stop();
      }
    });
  }

  it("reports an OpenAI preflight failure before selecting the next account through both clients", async () => {
    const resources = await startBYOKAttemptGateway("openai");
    try {
      const native = resources.native as FakeOpenAI;
      native.accountKeys = [FIRST, SECOND];
      native.keyPreflightErrors.set(FIRST, "overloaded");
      const expected = {
        requestedModelId: resources.modelID,
        attempts: [
          { provider: "openai", modelId: native.backendModel, outcome: "failed", error: { message: `preflight failure ${FIRST}`, type: "error", code: "overloaded", statusCode: 503 } },
          { provider: "openai", modelId: native.backendModel, outcome: "selected" },
        ],
      };
      for (const language of ["go", "typescript"] as const) {
        const before = resources.keys().length;
        const metadata = await byokMetadata(resources.gateway, language, "stream", resources.modelID, byokOptions("openai", [FIRST, SECOND]));
        assert.deepEqual(metadata?.gateway?.execution, expected, language);
        assert.deepEqual(resources.keys().slice(before), [FIRST, SECOND], language);
      }
      assert.deepEqual(native.violations, []);
    } finally {
      await resources.stop();
    }
  });

  it("returns an OpenAI quota setup error without trying the next account through either client", async () => {
    const resources = await startBYOKAttemptGateway("openai");
    try {
      const native = resources.native as FakeOpenAI;
      native.accountKeys = [FIRST, SECOND];
      native.keyPreflightErrors.set(FIRST, "insufficient_quota");
      const expected = {
        requestedModelId: resources.modelID,
        attempts: [{
          provider: "openai", modelId: native.backendModel, outcome: "failed",
          error: { message: `preflight failure ${FIRST}`, type: "error", code: "insufficient_quota", statusCode: 429 },
        }],
      };
      for (const language of ["go", "typescript"] as const) {
        const before = resources.keys().length;
        const { gateway, modelID } = resources;
        const options = byokOptions("openai", [FIRST, SECOND]);
        const rateLimit = { status: 429, category: "rate_limit_exceeded", retryable: true };
        if (language === "go") {
          const result = await captureGoClient(goClientBinaryPath, { mode: "stream", modelID, options, baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN });
          const error = result.error;
          assert.deepEqual({ status: error?.statusCode, category: error?.category, retryable: error?.isRetryable }, rateLimit);
          assert.equal(error.code, "rate_limit_exceeded");
          assert.deepEqual(error.apiError.data.providerMetadata.gateway.execution, expected);
        } else {
          await assert.rejects(async () => await gateway.client()(modelID).doStream(options), (error: any) => {
            assert.deepEqual({ status: error.statusCode, category: error.type, retryable: error.isRetryable }, rateLimit);
            assert.deepEqual(error.cause.data.providerMetadata.gateway.execution, expected);
            return true;
          });
        }
        assert.deepEqual(resources.keys().slice(before), [FIRST], language);
      }
      assert.deepEqual(native.violations, []);
    } finally {
      await resources.stop();
    }
  });

  it("keeps concurrent account attempts request-local and starts no account after setup cancellation", async () => {
    const resources = await startBYOKAttemptGateway("anthropic");
    try {
      const native = resources.native as FakeAnthropic;
      const pairs = Array.from({ length: 8 }, (_, i) => [`byok-concurrent-${i}-first`, `byok-concurrent-${i}-second`]);
      native.accountKeys = [...pairs.flat(), FIRST, SECOND];
      native.keyFailures = new Map(pairs.filter((_, i) => i % 2 === 0).map(([first]) => [first, 503]));
      const results = await Promise.all(pairs.map(async (keys, i) => {
        const mode = i % 4 < 2 ? "generate" : "stream";
        return { keys, failed: i % 2 === 0, metadata: await byokMetadata(resources.gateway, "typescript", mode, resources.modelID, byokOptions("anthropic", keys)) };
      }));
      for (const { keys: [first, second], failed, metadata } of results) {
        const selected = { provider: "anthropic", modelId: native.backendModel, outcome: "selected" };
        assert.deepEqual(metadata?.gateway?.execution, {
          requestedModelId: resources.modelID,
          attempts: failed
            ? [{ provider: "anthropic", modelId: native.backendModel, outcome: "failed", error: { message: `account failure ${first}`, type: "overloaded_error", statusCode: 503 } }, selected]
            : [selected],
        }, first);
        const own = resources.keys().filter((key) => key === first || key === second);
        assert.deepEqual(own, failed ? [first, second] : [first]);
      }
      assert.equal(resources.keys().length, pairs.length * 1.5);

      const before = resources.keys().length;
      const abort = new AbortController();
      const pending = resources.gateway.client()(resources.modelID).doStream({ ...byokOptions("anthropic", [FIRST, SECOND], "silent-unary-shutdown"), abortSignal: abort.signal });
      await poll(async () => resources.keys().length > before, 5_000, "first BYOK account request");
      abort.abort();
      await assert.rejects(async () => await pending);
      await native.waitForCancellation("silent-unary-shutdown");
      await new Promise((resolve) => setTimeout(resolve, 300));
      assert.deepEqual(resources.keys().slice(before), [FIRST]);
      assert.equal(await resources.gateway.ready(), true);
      assert.deepEqual(native.violations, []);
    } finally {
      await resources.stop();
    }
  });
});

describe("Cloud BYOK Vertex through the authenticated command", () => {
  it("uses ordered request accounts in both clients without borrowing the configured identity", async () => {
    const nativeModel = "claude-sonnet-4-6";
    const selector = `vertex/anthropic/${nativeModel}`;
    const responseModel = "actual-vertex-response";
    const accounts = ["first", "second", "operator"].map(name => ({
      project: `${name}-project`, location: "global",
      googleCredentials: {
        clientEmail: `${name}@example.test`,
        privateKey: generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" }).toString(),
      },
    }));
    const [first, second, operator] = accounts as [typeof accounts[number], typeof accounts[number], typeof accounts[number]];
    const rejected = new Set([first.googleCredentials.clientEmail]);
    const observed: string[] = [];
    const violations: string[] = [];
    const fake = createServer(async (req, res) => {
      const chunks: Uint8Array[] = [];
      for await (const chunk of req) chunks.push(chunk as Uint8Array);
      const raw = Buffer.concat(chunks).toString();
      res.setHeader("Content-Type", "application/json");
      if (req.headers.host === "oauth2.googleapis.com" && req.url === "/token") {
        const form = new URLSearchParams(raw);
        const claim = (form.get("assertion") ?? "").split(".")[1];
        const { iss, aud } = claim ? JSON.parse(Buffer.from(claim, "base64url").toString()) : {};
        if (aud !== "https://oauth2.googleapis.com/token" || ![first, second].some(account => account.googleCredentials.clientEmail === iss)) {
          violations.push("unexpected token account or audience");
          res.writeHead(400).end();
          return;
        }
        observed.push(`token:${iss}`);
        if (rejected.has(iss)) {
          res.writeHead(400).end('{"error":"invalid_grant","error_description":"oauth-only-marker"}');
          return;
        }
        res.end(JSON.stringify({ access_token: `bearer-${iss}`, token_type: "Bearer", expires_in: 3600 }));
        return;
      }
      const body = JSON.parse(raw);
      const stream = body.stream === true;
      const method = stream ? "streamRawPredict" : "rawPredict";
      if (req.headers.host !== "aiplatform.googleapis.com" || req.headers.authorization !== `Bearer bearer-${second.googleCredentials.clientEmail}` ||
          req.url !== `/v1/projects/${second.project}/locations/global/publishers/anthropic/models/${nativeModel}:${method}` ||
          body.anthropic_version !== "vertex-2023-10-16" || body.model !== undefined || raw.includes("googleCredentials")) {
        violations.push("unexpected inference target, authentication or body");
        res.writeHead(400).end();
        return;
      }
      observed.push(method);
      const message = { id: "msg_vertex_byok", type: "message", role: "assistant", model: responseModel, content: [], usage: { input_tokens: 2, output_tokens: 0 } };
      if (!stream) {
        res.end(JSON.stringify({ ...message, content: [{ type: "text", text: "vertex BYOK answer" }], stop_reason: "end_turn", usage: { input_tokens: 2, output_tokens: 1 } }));
        return;
      }
      const events = [
        { type: "message_start", message },
        { type: "content_block_start", index: 0, content_block: { type: "text", text: "" } },
        { type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "vertex BYOK answer" } },
        { type: "content_block_stop", index: 0 },
        { type: "message_delta", delta: { stop_reason: "end_turn" }, usage: { output_tokens: 1 } },
        { type: "message_stop" },
      ];
      res.writeHead(200, { "Content-Type": "text/event-stream" }).end(events.map(event => `event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`).join(""));
    });
    await new Promise<void>(resolve => fake.listen(0, "127.0.0.1", resolve));
    const address = fake.address();
    assert.ok(address && typeof address !== "string");
    const nativeURL = `http://127.0.0.1:${address.port}`;
    const bedrock = await startBedrock();
    let proxy: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
    let gateway: GatewayProcess | undefined;
    try {
      const cert = join(buildDirectory, "mixed-byok-proxy.pem");
      const key = join(buildDirectory, "mixed-byok-proxy.key");
      execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=Mixed BYOK test proxy", "-addext", "subjectAltName=DNS:oauth2.googleapis.com,DNS:aiplatform.googleapis.com,DNS:bedrock-runtime.us-east-2.amazonaws.com", "-keyout", key, "-out", cert], { stdio: "pipe" });
      proxy = await startNativeProviderProxy({ "oauth2.googleapis.com:443": nativeURL, "aiplatform.googleapis.com:443": nativeURL, [bedrockAuthority]: bedrock.url }, { cert: readFileSync(cert), key: readFileSync(key) });
      const catalog = `providers:
  operator-vertex:
    type: vertex
    auth: service-account
    serviceAccountKeyEnv: VERTEX_BYOK_OPERATOR_KEY
    project: ${operator.project}
    location: global
models:
  operator-model:
    name: Operator Vertex
    primary: {provider: operator-vertex, publisher: anthropic, model: ${nativeModel}}
`;
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, nativeURL, [], {
        ...nativeProxyEnvironment(proxy.url, cert),
        VERTEX_BYOK_OPERATOR_KEY: JSON.stringify({ type: "service_account", client_email: operator.googleCredentials.clientEmail, private_key: operator.googleCredentials.privateKey }),
      }, "cloud-gateway", catalog);
      const host = gateway;
      await assert.rejects(() => host.client().getAvailableModels(), /catalog discovery is unsupported for BYOK/);
      assert.deepEqual(observed, []);
      const call = cloudCall("fixture");
      const options = { ...call, providerOptions: { gateway: { byok: { vertex: [first, second] } } } };
      for (const invalid of [`vertex/${nativeModel}`, `vertex/google/${nativeModel}`, `vertex/Anthropic/${nativeModel}`, "vertex/anthropic/"]) {
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            assert.equal(await byokMetadata(host, language, mode, invalid, options, 400), undefined);
            const fallbackOptions = { ...call, providerOptions: { gateway: { byok: { vertex: [first, second] }, models: [invalid] } } };
            assert.equal(await byokMetadata(host, language, mode, selector, fallbackOptions, 400), undefined);
          }
        }
        assert.deepEqual(observed, []);
      }
      const attempted = { provider: "vertex", publisher: "anthropic", modelId: nativeModel };
      const failed = { ...attempted, outcome: "failed", error: { message: "upstream token exchange failed" } };
      for (const exhausted of [false, true]) {
        if (exhausted) rejected.add(second.googleCredentials.clientEmail);
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            observed.length = 0;
            const metadata = await byokMetadata(host, language, mode, selector, options, exhausted ? 502 : undefined);
            assert.deepEqual(metadata.gateway.execution, { requestedModelId: selector, attempts: [failed, exhausted ? failed : { ...attempted, outcome: "selected" }] });
            assert.equal(metadata.gateway.routing.totalProviderAttemptCount, 2);
            assert.equal(metadata.gateway.routing.finalProvider, exhausted ? undefined : "vertex");
            assert.deepEqual(observed, [`token:${first.googleCredentials.clientEmail}`, `token:${second.googleCredentials.clientEmail}`, ...(exhausted ? [] : [mode === "stream" ? "streamRawPredict" : "rawPredict"])]);
          }
        }
      }
      const primary = "anthropic/direct/model";
      const routed = { ...call, providerOptions: { gateway: {
        byok: { anthropic: [{ apiKey: "unused-direct" }], vertex: [first, second] },
        models: [selector], only: ["vertex"], order: ["anthropic", "vertex"],
      } } };
      rejected.delete(second.googleCredentials.clientEmail);
      for (const mode of ["generate", "stream"] as const) {
        for (const language of ["go", "typescript"] as const) {
          observed.length = 0;
          const metadata = await byokMetadata(host, language, mode, primary, routed);
          assert.deepEqual(metadata.gateway.execution, { requestedModelId: primary, attempts: [failed, { ...attempted, outcome: "selected" }] });
          assert.equal(metadata.gateway.routing.originalModelId, primary);
          assert.equal(metadata.gateway.routing.finalProvider, "vertex");
          assert.deepEqual(metadata.gateway.routing.modelAttempts.map((entry: { modelId: string }) => entry.modelId), [selector]);
          assert.deepEqual(observed, [`token:${first.googleCredentials.clientEmail}`, `token:${second.googleCredentials.clientEmail}`, mode === "stream" ? "streamRawPredict" : "rawPredict"]);
        }
      }
      const aws = { accessKeyId: "DUMMYMIXEDBEDROCK", secretAccessKey: "dummy-mixed-signing-secret", region: "us-east-2" };
      const bedrockSelector = `bedrock/${bedrockProfile}`;
      const bedrockAttempt = { provider: "bedrock", modelId: bedrockProfile };
      for (const vertexFirst of [true, false]) {
        const primary = vertexFirst ? selector : bedrockSelector;
        const secondary = vertexFirst ? bedrockSelector : selector;
        const byok = { vertex: [vertexFirst ? first : second], bedrock: [aws] };
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            observed.length = 0;
            const before = bedrock.requests.length;
            bedrock.state.byokFailures.clear();
            if (!vertexFirst) bedrock.state.byokFailures.set(aws.accessKeyId, { status: 503, secret: aws.secretAccessKey });
            const metadata = await byokMetadata(host, language, mode, primary, {
              ...call, providerOptions: { gateway: { byok, models: [secondary], only: ["vertex", "bedrock"], order: ["bedrock", "vertex"] } },
            });
            const attempts = metadata.gateway.execution.attempts;
            assert.deepEqual(attempts.map(({ error: _error, ...attempt }: any) => attempt), [
              { ...(vertexFirst ? attempted : bedrockAttempt), outcome: "failed" },
              { ...(vertexFirst ? bedrockAttempt : attempted), outcome: "selected" },
            ]);
            assert.equal(metadata.gateway.execution.requestedModelId, primary);
            assert.equal(metadata.gateway.execution.canonicalModelId, undefined);
            assert.deepEqual(metadata.gateway.routing.modelAttempts.map((entry: { modelId: string }) => entry.modelId), [primary, secondary]);
            assert.deepEqual(observed, vertexFirst ? [`token:${first.googleCredentials.clientEmail}`] : [
              `token:${second.googleCredentials.clientEmail}`, mode === "stream" ? "streamRawPredict" : "rawPredict",
            ]);
            assert.equal(bedrock.requests.length, before + 1);
            const native = bedrock.requests.at(-1)!;
            assert.equal(native.path, `/model/${encodeURIComponent(bedrockProfile)}/converse${mode === "stream" ? "-stream" : ""}`);
            assert.match(String(native.headers.authorization), /^AWS4-HMAC-SHA256 Credential=DUMMYMIXEDBEDROCK\/\d{8}\/us-east-2\/bedrock\/aws4_request,/);
            assert.equal(native.headers["x-amz-security-token"], undefined);
            assert.ok(verifiesConverseSignature(native, aws.secretAccessKey));
            assertCloudPrivateValuesAbsent(JSON.stringify([metadata, native.body]), [aws.accessKeyId, aws.secretAccessKey, "PRIVATE KEY", "googleCredentials"]);
          }
        }
      }
      assert.deepEqual(violations, []);
      await host.stop();
      assertCloudPrivateValuesAbsent(host.stderr, [aws.accessKeyId, aws.secretAccessKey, "oauth-only-marker", "PRIVATE KEY", "unused-direct", ...accounts.map(account => account.googleCredentials.clientEmail)]);
    } finally {
      await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => proxy?.stop() ?? Promise.resolve(), () => bedrock.stop(), () => {
        fake.closeAllConnections();
        return new Promise<void>(resolve => fake.close(() => resolve()));
      });
    }
  });
});

describe("Cloud BYOK through the platform host (test-signed identities, dummy native trust)", () => {
  it("rejects the native proxy certificate without explicit test trust", async () => {
    const [native, gateway] = await startCloudGateway([], undefined, { GATEWAY_TEST_CA_FILE: "" });
    try {
      await assert.rejects(async () => gateway.client()(BYOK_MODEL).doGenerate(cloudCall("unary")), (error: unknown) => {
        assert.equal((error as { statusCode?: number }).statusCode, 502);
        return true;
      });
      assert.equal(native.requests.length, 0);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });

  it("rejects invalid explicit test trust without affecting the production binary", async () => {
    const certificate = join(buildDirectory, "invalid-test-ca.pem");
    writeFileSync(certificate, "not a certificate");
    await assert.rejects(startCloudGateway([], undefined, { GATEWAY_TEST_CA_FILE: certificate }), /gateway test: invalid certificate file/);
    const [fake, gateway] = await startGateway([], { GATEWAY_TEST_CA_FILE: certificate, GODEBUG: "x509usefallbackroots=1" });
    try {
      assert.equal(await gateway.ready(), true);
      assert.ok(!gateway.stderr.includes("gateway test: invalid certificate file"));
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });
  for (const collision of [false, true]) {
    it(`preserves Cloud BYOK echoes and protects configured summary keys, collision=${collision}`, async () => {
      const observer = await FakeAgentObservability.start();
      const configuredKey = collision ? "request-only-key" : "integration-anthropic-key";
      let resources: Awaited<ReturnType<typeof startCloudGateway>> | undefined;
      try {
        resources = await startCloudGateway([
          "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
          "--no-agento11y.tls",
        ], undefined, { GATEWAY_TEST_ANTHROPIC_KEY: configuredKey, GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" });
        const [native, gateway] = resources;
        native.streamErrorMessage = `provider-echo request-only-key ${configuredKey} integration-agento11y-key static-gateway-key backend-private`;
        const options = { ...cloudCall("normal-stream"), providerOptions: { gateway: { byok: { anthropic: [{ apiKey: "request-only-key" }, { apiKey: "unused-second-key" }] } } } };
        const expected = { message: `provider-echo ${collision ? "[REDACTED]" : "request-only-key"} [REDACTED] [REDACTED] static-gateway-key backend-private`, type: "api_error", statusCode: 500 };
        const ts = await collectStream((await gateway.client()(BYOK_MODEL).doStream(options)).stream);
        const go = await captureGoClient(goClientBinaryPath, { mode: "stream", modelID: BYOK_MODEL, options, baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN });
        assert.equal(go.error, undefined);
        const selected = { gateway: {
          execution: { requestedModelId: BYOK_MODEL, attempts: [{ provider: "anthropic", modelId: "request-only-native", outcome: "selected" }] },
          routing: {
            originalModelId: BYOK_MODEL, resolvedProvider: "anthropic", finalProvider: "anthropic", modelAttemptCount: 1, totalProviderAttemptCount: 1,
            modelAttempts: [{ modelId: BYOK_MODEL, success: true, providerAttemptCount: 1, providerAttempts: [{ provider: "anthropic", success: true }] }],
          },
        } };
        for (const parts of [ts, go.parts]) {
          const errors = parts.filter((part: { type: string; error?: { data?: { nativeError?: unknown } } }) => part.type === "error" && part.error?.data?.nativeError !== undefined);
          assert.equal(errors.length, 1);
          assert.deepEqual(errors[0].error.data, { nativeError: expected, providerMetadata: selected });
          for (const part of parts.filter((part: { type: string }) => part.type === "error")) assert.deepEqual(part.error.data.providerMetadata, selected);
          const text = parts.filter((part: { type: string }) => part.type === "text-delta").map((part: { delta: string }) => part.delta).join("");
          assert.equal(text, native.streamErrorMessage);
          assert.equal(errors[0].error.statusCode, 502);
          assert.equal(errors[0].error.retryable ?? errors[0].error.isRetryable, true);
          assert.ok(parts.every((part: { type: string }) => part.type !== "finish"));
          assert.equal(parts.at(-1).type, "error");
          assert.ok(!JSON.stringify(parts).includes('"canonicalModelId"'));
          assert.ok(!JSON.stringify(parts).includes('"providerInstance"'));
        }
        assert.equal(native.requests.length, 2);
        assert.ok(native.requests.every(request => request.apiKey === "request-only-key"));
        const metrics = await gateway.metrics();
        await gateway.stop();
        assertCloudPrivateValuesAbsent(gateway.stderr + metrics, ["request-only-key", "unused-second-key", "provider-echo", "static-gateway-key", "integration-agento11y-key"]);
        assert.deepEqual(native.violations, []);
      } finally {
        await settleCleanup(...(resources ? [() => resources![1].stop(), () => resources![0].stop()] : []), () => observer.stop());
      }
    });
  }
  it("distinguishes native credential rejection from Gateway authentication without rotating keys or echoing them in fixed error fields", async () => {
    const [native, gateway] = await startCloudGateway();
    native.failureStatus = 401;
    try {
      const options = { ...cloudCall("unary"), providerOptions: { gateway: { byok: { anthropic: [{ apiKey: "request-only-key" }, { apiKey: "unused-second-key" }] } } } };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, {
          mode, modelID: BYOK_MODEL, options,
          baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
        });
        assert.equal(go.error?.statusCode, 424);
        assert.equal(go.error?.category, "failed_dependency");
        const expected = { error: { message: "failed dependency", type: "failed_dependency", param: null, code: "failed_dependency" } };
        const rejected = { gateway: {
          execution: { requestedModelId: BYOK_MODEL, attempts: [{ provider: "anthropic", modelId: "request-only-native", outcome: "failed", error: { message: "provider-secret-response request-only-key backend-private", type: "api_error", statusCode: 401 } }] },
          routing: {
            originalModelId: BYOK_MODEL, resolvedProvider: "anthropic", modelAttemptCount: 1, totalProviderAttemptCount: 1,
            modelAttempts: [{ modelId: BYOK_MODEL, success: false, providerAttemptCount: 1, providerAttempts: [{ provider: "anthropic", success: false, statusCode: 401 }] }],
          },
        } };
        const { providerMetadata: goMetadata, ...goBase } = go.error.apiError.data;
        assert.deepEqual(goBase, expected);
        assert.deepEqual(goMetadata, rejected);
        assertCloudPrivateValuesAbsent(JSON.stringify(go.error), ["unused-second-key"]);
        assertCloudPrivateValuesAbsent(JSON.stringify(goBase) + go.error.message, ["request-only-key"]);
        const model = gateway.client()(BYOK_MODEL);
        await assert.rejects(async () => mode === "generate" ? model.doGenerate(options) : model.doStream(options), (error: unknown) => {
          const failure = error as { statusCode?: number; message: string; cause?: { data?: { providerMetadata?: unknown } } };
          assert.equal(failure.statusCode, 424);
          const { providerMetadata, ...base } = failure.cause?.data ?? {};
          assert.deepEqual(base, expected);
          assert.deepEqual(providerMetadata, rejected);
          assertCloudPrivateValuesAbsent(JSON.stringify(failure.cause?.data), ["unused-second-key"]);
          assertCloudPrivateValuesAbsent(JSON.stringify(base) + failure.message, ["request-only-key"]);
          return true;
        });
      }
      assert.equal(native.requests.length, 4);
      assert.ok(native.requests.every(request => request.apiKey === "request-only-key"));
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="byok"\} 4$/m);
      assert.doesNotMatch(metrics, /decision="refused"/);
      await gateway.stop();
      assertCloudPrivateValuesAbsent(gateway.stderr + metrics, ["request-only-key", "unused-second-key"]);
    } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
  });

  it("executes request-only OpenAI Responses with both clients and no configured account", async () => {
    const configured = await FakeAnthropic.start();
    const native = await FakeOpenAI.start(false);
    native.apiKey = "request-only-openai";
    native.backendModel = "request-only-native@revision+" + "x".repeat(140);
    const proxy = await startNativeProviderProxy({ "api.openai.com:443": native.url });
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, configured.url, [], {
        ...nativeProxyEnvironment(proxy.url),
        OPENAI_API_KEY: "ambient-private-key", OPENAI_BASE_URL: configured.url,
        OPENAI_ORG_ID: "ambient-private-org", OPENAI_PROJECT_ID: "ambient-private-project",
      }, "cloud-gateway");
      gateway.nativeProxy = proxy;
      const modelID = `openai/${native.backendModel}`;
      const options: LanguageModelV4CallOptions = {
        prompt: [
          { role: "user", content: [{ type: "text", text: "previous question" }] },
          { role: "assistant", content: [{ type: "text", text: "previous answer" }] },
          { role: "user", content: [{ type: "text", text: "continue" }] },
        ],
        maxOutputTokens: 32,
        providerOptions: {
          gateway: { byok: { openai: [{ apiKey: "request-only-openai" }, { apiKey: "unused-openai-second" }], anthropic: [{ apiKey: "unused-private-key" }] } },
          openai: { store: false },
        },
      };
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, {
          mode, modelID, options,
          baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
        });
        assert.equal(go.error, undefined);
        const model = gateway.client()(modelID);
        if (mode === "generate") {
          const ts = await model.doGenerate(options);
          assert.deepEqual(go.result.content, ts.content);
        } else {
          const ts = await collectStream((await model.doStream(options)).stream);
          assert.ok(ts.some(part => part.type === "finish"));
          assert.equal(go.parts.filter((part: { type: string }) => part.type === "text-delta").map((part: { delta: string }) => part.delta).join(""),
            ts.filter(part => part.type === "text-delta").map(part => part.delta).join(""));
        }
      }
      const reasoningOptions: LanguageModelV4CallOptions = { ...options, prompt: [...options.prompt.slice(0, 2), { role: "user", content: [{ type: "text", text: "wp17-reasoning" }] }] };
      const goReasoning = await captureGoClient(goClientBinaryPath, {
        mode: "stream", modelID, options: reasoningOptions,
        baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN,
      });
      assert.equal(goReasoning.error, undefined);
      const tsReasoning = await collectStream((await gateway.client()(modelID).doStream(reasoningOptions)).stream);
      assert.equal(goReasoning.parts.filter((part: { type: string }) => part.type === "reasoning-delta").map((part: { delta: string }) => part.delta).join(""), "private thought");
      assert.equal(tsReasoning.filter(part => part.type === "reasoning-delta").map(part => part.delta).join(""), "private thought");
      assert.equal(configured.requests.length, 0);
      assert.equal(native.requests.length, 6);
      for (const request of native.requests) {
        assert.equal(request.body.store, false);
        assert.equal(request.headers["openai-organization"], undefined);
        assert.equal(request.headers["openai-project"], undefined);
        assert.ok(JSON.stringify(request.body).includes("previous answer"));
        assert.ok(!JSON.stringify(request.body).includes("byok"));
      }
      assert.deepEqual(native.violations, []);
      await gateway.stop();
      assertCloudPrivateValuesAbsent(gateway.stderr, ["request-only-openai", "unused-private-key", "ambient-private-key", "ambient-private-org", "ambient-private-project"]);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : [() => proxy.stop()]), () => native.stop(), () => configured.stop());
    }
  });

  it("isolates simultaneous configured and BYOK accounts and cancels both populations on shutdown", async () => {
    const configured = await FakeAnthropic.start();
    const [native, gateway] = await startCloudGateway([], configured.url);
    try {
      const internalToken = await gateway.credential({ kind: "service", service: INTERNAL_SERVICE });
      const privateClient = gateway.accessTokenClient(internalToken);
      const cloudClient = gateway.client();
      const [privateResult, cloudResult] = await Promise.all([
        privateClient("assistant").doGenerate({ prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }], maxOutputTokens: 32 }),
        cloudClient(BYOK_MODEL).doGenerate(cloudCall("unary")),
      ]);
      assert.deepEqual(privateResult.content, cloudResult.content);
      assert.equal(configured.requests.length, 1);
      assert.equal(native.requests.length, 1);
      assert.equal(configured.requests[0]!.apiKey, "integration-anthropic-key");
      assert.equal(native.requests[0]!.apiKey, "request-only-key");
      assert.equal(configured.requests[0]!.body.model, "backend-private");
      assert.equal(native.requests[0]!.body.model, "request-only-native");
      assert.deepEqual((await privateClient.getAvailableModels()).models.map(row => row.id), ["grafana/assistant"]);
      await assert.rejects(gateway.client().getAvailableModels(), GatewayInvalidRequestError.isInstance);
      await assert.rejects(async () => privateClient("assistant").doGenerate(cloudCall("unary")), GatewayInvalidRequestError.isInstance);
      for (const id of ["assistant", "grafana/assistant", "unsupported/model"]) {
        await assert.rejects(async () => cloudClient(id).doGenerate(cloudCall("unary")), GatewayInvalidRequestError.isInstance);
      }
      await assert.rejects(async () => cloudClient(BYOK_MODEL).doGenerate({ prompt: [] }), GatewayInvalidRequestError.isInstance);
      const anonymous = await rawHTTPRequest(`${gateway.baseURL}/config`, "GET", [["X-Scope-OrgID", "27038"]]);
      const accessTokenAsBearer = await rawHTTPRequest(`${gateway.baseURL}/config`, "GET", [["Authorization", `Bearer ${internalToken}`]]);
      assert.equal(anonymous.status, 401);
      assert.equal(accessTokenAsBearer.status, 401);
      assert.equal(configured.requests.length, 1);
      assert.equal(native.requests.length, 1);
      const metrics = await gateway.metrics();
      assert.match(metrics, /decision="configured"/);
      assert.match(metrics, /decision="byok"/);
      assert.match(metrics, /model="byok"/);
      assert.ok(!metrics.includes(BYOK_MODEL));
      const streams = await Promise.all([
        privateClient("assistant").doStream({ prompt: [{ role: "user", content: [{ type: "text", text: "silent-shutdown" }] }], maxOutputTokens: 32 }),
        cloudClient(BYOK_MODEL).doStream(cloudCall("silent-shutdown")),
      ]);
      const readers = streams.map(result => result.stream.getReader());
      for (const reader of readers) assert.equal((await withTimeout(reader.read(), 2_000, "first native part")).value?.type, "stream-start");
      const stopping = gateway.stop();
      await Promise.all([configured.waitForCancellation("silent-shutdown"), native.waitForCancellation("silent-shutdown"), stopping]);
      await Promise.all(readers.map(reader => reader.cancel().catch(() => {})));
      assertCloudPrivateValuesAbsent(gateway.stderr + metrics, ["integration-anthropic-key", "request-only-key", internalToken]);
      assert.ok(gateway.stderr.includes(`"ai_sdk.model":"${BYOK_MODEL}"`));
      assert.deepEqual(configured.violations, []);
      assert.deepEqual(native.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => native.stop(), () => configured.stop());
    }
  });

  for (const { client, mode } of [
    { client: "go", mode: "stream" },
    { client: "typescript", mode: "generate" },
    { client: "typescript", mode: "stream" },
  ] as const) {
    for (const maxOutputTokens of [undefined, 32]) {
      it(`preserves ${client} high-level ${mode} calls through the platform host with ${maxOutputTokens === undefined ? "default" : "explicit"} token limits`, async () => {
        const [fake, gateway] = await startCloudGateway();
        const recorder = await RecordingProxy.start(gateway.url);
        try {
          const prompt = "normal-stream";
          let text: string;
          if (client === "go") {
            const result = await captureGoClient(goStreamTextBinaryPath, {
              baseURL: recorder.baseURL(gateway), serviceAccountToken: TEST_TOKEN,
              mode: "stream-text", modelID: BYOK_MODEL,
              options: { prompt: [{ role: "user", content: [{ type: "text", text: prompt }] }], maxOutputTokens, providerOptions: BYOK_OPTIONS },
            });
            assert.equal(result.error, undefined);
            text = result.text;
          } else {
            const options = { model: createGateway({ apiKey: TEST_TOKEN, baseURL: recorder.baseURL(gateway) })(BYOK_MODEL), prompt, maxOutputTokens, maxRetries: 0, providerOptions: BYOK_OPTIONS };
            if (mode === "generate") {
              const result = await generateText(options);
              assert.equal(result.finishReason, "stop");
              text = result.text;
            } else {
              const result = streamText(options);
              text = await result.text;
              assert.equal(await result.finishReason, "stop");
            }
          }
          assert.equal(recorder.received.length, 1);
          const request = recorder.received[0]!;
          const body = JSON.parse(request.body);
          assert.deepEqual(body.toolChoice, { type: "auto" });
          assert.deepEqual(body.prompt, [{ role: "user", content: [{ type: "text", text: prompt }] }]);
          assert.equal(body.maxOutputTokens, maxOutputTokens);
          assert.equal(Object.hasOwn(body, "maxOutputTokens"), maxOutputTokens !== undefined);
          assert.ok(body.tools === undefined || body.tools.length === 0);
          assert.equal(request.headers["ai-language-model-streaming"], String(mode === "stream"));
          assert.equal(request.headers.authorization, `Bearer ${TEST_TOKEN}`);
          assert.equal(fake.requests.length, 1);
          assert.equal(text, mode === "stream" ? "hello from fake Anthropic stream" : "hello from fake Anthropic");
          assert.equal(fake.requests[0]!.body.tool_choice, undefined);
          assert.equal(fake.requests[0]!.body.max_tokens, maxOutputTokens ?? 4096);
          if (client === "typescript" && mode === "generate") {
            assert.equal(body.headers["user-agent"].split(/\s/, 1)[0], `ai/${packageManifest.dependencies.ai}`);
            assert.equal(singleHeader(fake.requests[0]!.headers["user-agent"]), body.headers["user-agent"]);
          }
          assert.equal(fake.requests[0]!.apiKey, "request-only-key");
          assert.deepEqual(fake.violations, []);
          const metrics = await gateway.metrics();
          await gateway.stop();
          assertCloudPrivateValuesAbsent(JSON.stringify([text, metrics, gateway.stderr, fake.requests]), [
            ...CLOUD_PRIVATE_VALUES,
          ]);
        } finally {
          await settleCleanup(() => recorder.stop(), () => gateway.stop(), () => fake.stop());
        }
      });
    }
  }
});

describe("platform caller access in cloud mode", () => {
  it("serves configured models to internal Go callers directly and on behalf of users", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "cloud-gateway");
      const cap = await gateway.credential({ kind: "access-policy", service: INTERNAL_SERVICE });
      const tokenExchange = { CAPToken: cap, Namespace: TEST_NAMESPACE, Audience: GATEWAY_AUDIENCE, BaseURL: gateway.apiRoot, TokenExchangeURL: `${gateway.url}/platformhost/exchange` };
      const userIDToken = await gateway.credential({ kind: "id-token", identityType: "user", uid: "private-user-uid" });
      const delegated = await gateway.credential({ kind: "delegated", service: "other-app", identityType: "user", uid: "private-user-uid" });
      for (const onBehalfOf of [undefined, userIDToken, delegated]) {
        const base = { tokenExchange, ...(onBehalfOf ? { onBehalfOf } : {}), modelID: "assistant" };
        const discovery = await captureGoClient(goClientBinaryPath, { ...base, mode: "discovery" });
        assert.equal(discovery.error, undefined);
        assert.deepEqual(discovery.models.map((model: { id: string }) => model.id), ["grafana/assistant"]);
        const unary = await captureGoClient(goClientBinaryPath, { ...base, mode: "generate", options: { prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }], maxOutputTokens: 32 } });
        assert.equal(unary.error, undefined);
        assert.deepEqual(unary.result.content, [{ type: "text", text: "hello from fake Anthropic" }]);
        const stream = await captureGoClient(goClientBinaryPath, { ...base, mode: "stream", options: { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 32 } });
        assert.equal(stream.error, undefined);
        assert.equal(stream.parts.at(-1).type, "finish");
        assertConsumerSecretsAbsent([discovery, unary, stream], [cap, userIDToken, delegated]);
      }
      assert.equal(fake.requests.length, 6);
      assert.ok(fake.requests.every((request) => request.apiKey === "integration-anthropic-key"));
      for (const secret of [cap, userIDToken, delegated, "private-user-uid"]) assert.ok(!JSON.stringify(fake.requests).includes(secret));
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="configured"\} 9$/m);
      assert.doesNotMatch(metrics, /decision="(?:byok|refused)"/);
      await gateway.stop();
      assert.ok(gateway.stderr.includes(`"caller_service":"${INTERNAL_SERVICE}"`));
      assert.ok(gateway.stderr.includes(`"caller_identity":"user:private-user-uid"`));
      assertPrivateValuesAbsent([metrics], fake, ["private-user-uid"]);
      assertPrivateValuesAbsent([metrics, gateway.stderr], fake, [cap, userIDToken, delegated, "other-app"]);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop());
    }
  });

  it("serves configured models for several namespaces through one internal Go client", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "cloud-gateway");
      const cap = await gateway.credential({ kind: "access-policy", service: INTERNAL_SERVICE });
      const namespaces = [TEST_NAMESPACE, "stacks-41557"];
      const users = await Promise.all(namespaces.map((namespace) => gateway!.credential({ kind: "id-token", identityType: "user", uid: "private-user-uid", namespace })));
      const options = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 32 };
      const exchange = { CAPToken: cap, Audience: GATEWAY_AUDIENCE, BaseURL: gateway.apiRoot, TokenExchangeURL: `${gateway.url}/platformhost/exchange` };
      const perStack = await captureGoClient(goClientBinaryPath, {
        mode: "namespaces", modelID: "assistant", options, tokenExchange: exchange,
        namespaceCalls: [...namespaces.map((namespace) => ({ namespace })), ...namespaces.map((namespace, index) => ({ namespace, onBehalfOf: users[index] }))],
      });
      const wildcard = await captureGoClient(goClientBinaryPath, {
        mode: "namespaces", modelID: "assistant", options, tokenExchange: { ...exchange, Namespace: "*" },
        namespaceCalls: namespaces.map((namespace) => ({ namespace })),
      });
      for (const [capture, expected] of [[perStack, [...namespaces, ...namespaces]], [wildcard, namespaces]] as const) {
        assert.equal(capture.error, undefined);
        assert.deepEqual(capture.namespaceCalls.map((call: { namespace: string }) => call.namespace), expected);
        for (const call of capture.namespaceCalls) {
          assert.deepEqual(call.models.map((model: { id: string }) => model.id), ["grafana/assistant"]);
          assert.deepEqual(call.content, [{ type: "text", text: "hello from fake Anthropic" }]);
          assert.equal(call.parts.at(-1).type, "finish");
        }
        assertConsumerSecretsAbsent([capture], [cap, ...users]);
      }
      assert.equal(fake.requests.length, 12);
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="configured"\} 18$/m);
      assert.doesNotMatch(metrics, /decision="(?:byok|refused)"/);
      await gateway.stop();
      for (const namespace of namespaces) assert.ok(gateway.stderr.includes(namespace), `Gateway observed ${namespace}`);
      assert.ok(gateway.stderr.includes(`"caller_identity":"user:private-user-uid"`));
      assertPrivateValuesAbsent([metrics], fake, ["private-user-uid"]);
      assertPrivateValuesAbsent([metrics, gateway.stderr], fake, [cap, ...users]);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop());
    }
  });

  it("refuses relayed, anonymous and unauthenticated callers before any work", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "cloud-gateway");
      const internal = await gateway.credential({ kind: "service", service: INTERNAL_SERVICE });
      const relayed = await gateway.credential({ kind: "relay", service: "relay-service", subject: internal });
      const anonymous = await gateway.credential({ kind: "session", identityType: "anonymous", uid: "viewer" });
      const unlisted = await gateway.credential({ kind: "access-policy", service: "relay-service" });
      const permission = '{"error":{"message":"forbidden","type":"forbidden","param":null,"code":"forbidden"}}';
      const callers: Array<Record<string, string>> = [{ "X-Access-Token": relayed }, { Cookie: `grafana_session=${anonymous}` }];
      for (const headers of callers) {
        const discovery: Response = await fetch(`${gateway.baseURL}/config`, { headers });
        assert.equal(discovery.status, 403);
        assert.equal(await discovery.text(), permission);
        const inference = await rawHTTPRequest(`${gateway.baseURL}/language-model`, "POST", [...Object.entries(headers), ["Content-Type", "application/json"], ["ai-language-model-specification-version", "4"], ["ai-language-model-id", "assistant"], ["ai-language-model-streaming", "false"]], JSON.stringify({ prompt: [] }));
        assert.equal(inference.status, 403);
      }
      await assert.rejects(gateway.accessTokenClient(relayed).getAvailableModels());
      const go = await captureGoClient(goClientBinaryPath, { mode: "discovery", tokenExchange: { CAPToken: unlisted, Namespace: TEST_NAMESPACE, Audience: GATEWAY_AUDIENCE, BaseURL: gateway.apiRoot, TokenExchangeURL: `${gateway.url}/platformhost/exchange` } });
      assert.equal(go.error?.statusCode, 403);
      assert.equal((await fetch(`${gateway.baseURL}/config`)).status, 401);
      assert.equal(fake.requests.length, 0);
      const metrics = await gateway.metrics();
      assert.match(metrics, /grafana_ai_gateway_access_decisions_total\{decision="refused"\} 6$/m);
      assert.doesNotMatch(metrics, /decision="(?:configured|byok)"/);
      await gateway.stop();
      assertPrivateValuesAbsent([metrics, gateway.stderr], fake, [internal, relayed, anonymous, unlisted, "relay-service", "viewer"]);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => fake.stop());
    }
  });
});

describe("authenticated OpenAI-compatible Gateway command", () => {
  it("forwards native provider options and refuses host and credential values", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const client = gateway.client();
      await client("compatible").doGenerate({
        prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }],
        maxOutputTokens: 32,
        providerOptions: {
          openaiCompatible: { reasoningEffort: "low", user: "caller-supplied-user" },
        },
        headers: { "X-Contract-Body": "carried" },
      });

      const forwarded = fake.requests.at(-1);
      assert.ok(forwarded, "the backend received the request");
      assert.equal(forwarded.body.reasoning_effort, "low");
      assert.equal(forwarded.body.user, "caller-supplied-user");
      assert.equal(singleHeader(forwarded.headers["x-contract-body"]), "carried");
      assert.equal(singleHeader(forwarded.headers.authorization), "Bearer integration-compatible-key",
        "the gateway's backend credential is the one presented upstream");

      for (const [rejected, message] of [
        [{ providerOptions: { gateway: { tenant: "other" } } }, "unsupported gateway control; supported controls are models, order and only, plus byok for request credentials"],
        [{ headers: { "x-api-key": "caller-controlled" } }, "protected call header"],
        [{ providerOptions: { compatibleBackend: { model: "someone-elses-model" } } }, "invalid request"],
      ] as const) {
        await assert.rejects(
          async () => await client("compatible").doGenerate({
            prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }],
            maxOutputTokens: 32,
            ...rejected,
          }),
          (error: unknown) => GatewayInvalidRequestError.isInstance(error) && error.message === message,
          `refused as ${message}, not by an unrelated failure`,
        );
      }
      const refusedBodies = JSON.stringify(fake.requests.map((request: { body: unknown }) => request.body));
      for (const refused of ["caller-controlled", "tenant", "someone-elses-model"]) {
        assert.ok(!refusedBodies.includes(refused), "a refused value never reaches the backend");
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("refuses provider options that restructure a validated message, in both modes", async () => {
    // A namespace field that reaches the provider's message or part metadata is
    // spread over the entry it builds, so it can reinstate content the runtime
    // refused to map. Every one of these must be refused before the call.
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const client = gateway.client();
      const structural: Record<string, JSONValue> = {
        content: [{ type: "image_url", image_url: { url: "https://caller.example/x.png" } }],
        role: "tool",
        type: "image_url",
        image_url: { url: "https://caller.example/x.png" },
        tool_calls: [{ id: "call_1", type: "function", function: { name: "f", arguments: "{}" } }],
      };
      for (const [field, value] of Object.entries(structural)) {
        for (const mode of ["generate", "stream"] as const) {
          const options = {
            prompt: [{
              role: "user" as const,
              content: [
                { type: "text" as const, text: "unary", ...(field === "type" || field === "image_url" ? { providerOptions: { openaiCompatible: { [field]: value } } } : {}) },
                { type: "text" as const, text: "tail" },
              ],
              ...(field === "type" || field === "image_url" ? {} : { providerOptions: { openaiCompatible: { [field]: value } } }),
            }],
            maxOutputTokens: 32,
          };
          await assert.rejects(
            async () => mode === "generate"
              ? await client("compatible").doGenerate(options)
              : await collectGatewayStream((await client("compatible").doStream(options)).stream),
            (error: unknown) => GatewayInvalidRequestError.isInstance(error) && error.message === "invalid request",
            `${field} in ${mode} mode is refused at its consuming scope`,
          );
        }
      }
      assert.equal(fake.requests.length, 0, "a refused request never reaches the backend");
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("forwards nested provider options and call headers to the backend, in both modes", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const client = gateway.client();
      for (const mode of ["generate", "stream"] as const) {
        const options = {
          prompt: [
            {
              role: "system" as const,
              content: "be brief",
              providerOptions: { openaiCompatible: { system_marker: `system-${mode}` } },
            },
            {
              // Two parts, because upstream collapses a lone text part into the
              // message and uses the part's metadata for it.
              role: "user" as const,
              content: [
                { type: "text" as const, text: mode === "stream" ? "normal-stream" : "unary", providerOptions: { openaiCompatible: { part_marker: `part-${mode}` } } },
                { type: "text" as const, text: "tail" },
              ],
              providerOptions: { openaiCompatible: { message_marker: `message-${mode}` } },
            },
          ],
          maxOutputTokens: 32,
          providerOptions: { openaiCompatible: { user: `root-${mode}` } },
          headers: { "X-Contract-Body": `header-${mode}` },
        };
        if (mode === "generate") {
          await client("compatible").doGenerate(options);
        } else {
          await collectGatewayStream((await client("compatible").doStream(options)).stream);
        }

        const forwarded = fake.requests.at(-1);
        assert.ok(forwarded, `the backend received the ${mode} request`);
        const body = forwarded.body as { user?: string; stream?: boolean; messages: Array<Record<string, unknown>> };
        assert.equal(body.user, `root-${mode}`, "root options reach the backend");
        assert.equal(singleHeader(forwarded.headers["x-contract-body"]), `header-${mode}`, "call headers reach the backend");
        assert.equal(body.stream ?? false, mode === "stream", "the mode the caller asked for is the mode sent upstream");
        const [system, user] = body.messages;
        assert.equal(system!.system_marker, `system-${mode}`, "system-message options reach the backend");
        assert.equal(user!.message_marker, `message-${mode}`, "message options reach the backend");
        const parts = user!.content as Array<Record<string, unknown>>;
        assert.equal(parts[0]!.part_marker, `part-${mode}`, "text-part options reach the backend");
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });

  it("returns reasoning-only paid unary once and replays high-level history in both clients", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const model = gateway.client()("compatible");
      const unary = await generateText({model,prompt:"wp17-reasoning"});
      assert.equal(fake.requests.length,1);
      assert.equal(unary.reasoningText,"private thought");
      const first=streamText({model,prompt:"wp17-reasoning",maxOutputTokens:64});
      const response=await first.response;
      assert.equal(await first.reasoningText,"private thought");
      const second=streamText({model,messages:[{role:"user",content:"wp17-reasoning"},...response.messages],maxOutputTokens:64});
      await second.consumeStream();
      assert.equal(fake.requests.length,3);
      assert.ok(JSON.stringify(fake.requests[2].body.messages).includes("private thought"));
      const go=await captureGoClient(goStreamTextBinaryPath,{baseURL:gateway.baseURL,serviceAccountToken:TEST_TOKEN,modelID:"compatible",mode:"reasoning-replay",options:{prompt:[{role:"user",content:[{type:"text",text:"wp17-reasoning"}]}],maxOutputTokens:64}});
      assert.equal(go.error,undefined);
      assert.equal(fake.requests.length,5);
      assert.deepEqual(fake.requests[4].body.messages,fake.requests[2].body.messages);
      assert.deepEqual(fake.violations,[]);
    } finally { await gateway.stop(); await fake.stop(); }
  });

  it("ignores foreign MCP settings without changing compatible inference or credentials", async () => {
    const observer = await FakeAgentObservability.start();
    let resources: [FakeCompatible, GatewayProcess] | undefined;
    let mcpInvocations = 0;
    const mcp = createServer((request, response) => {
      mcpInvocations++;
      request.resume();
      response.writeHead(503);
      response.end();
    });
    try {
      await new Promise<void>(resolve => mcp.listen(0, "127.0.0.1", resolve));
      const address = mcp.address();
      assert.ok(address != null && typeof address !== "string");
      const mcpURL = `http://127.0.0.1:${address.port}/mcp`;
      const mcpToken = "compatible-foreign-mcp-token";
      resources = await startCompatibleGateway([
        "--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`,
        "--no-agento11y.tls",
      ], { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" });
      const [fake, gateway] = resources;
      for (const mode of ["generate", "stream"] as const) {
        for (const implementation of ["go", "vercel"] as const) {
          const options: LanguageModelV4CallOptions = {
            prompt: [{ role: "user", content: [{ type: "text", text: mode === "stream" ? "normal-stream" : "unary" }] }],
            maxOutputTokens: 32,
            providerOptions: { anthropic: { mcpServers: [{ type: "url", name: "foreign-mcp", url: mcpURL, authorizationToken: mcpToken }] } },
          };
          const before = fake.requests.length;
          let publicResponse: unknown;
          if (implementation === "go") {
            const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "compatible", mode, options });
            assert.equal(go.error, undefined);
            if (mode === "generate") {
              assert.deepEqual(go.result.content, [{ type: "text", text: "hello from fake compatible" }]);
              publicResponse = { content: go.result.content, finishReason: go.result.finishReason, usage: go.result.usage, warnings: go.result.warnings, providerMetadata: go.result.providerMetadata, response: go.result.response };
            } else {
              assert.equal(go.canceled, false);
              assertNativeOptionStream(go.parts);
              assert.equal(go.parts.filter((part: any) => part.type === "text-delta").map((part: any) => part.delta).join(""), "hello from fake compatible stream");
              publicResponse = go.parts;
            }
          } else if (mode === "generate") {
            const result = await gateway.client()("compatible").doGenerate(options);
            assert.deepEqual(result.content, [{ type: "text", text: "hello from fake compatible" }]);
            publicResponse = { content: result.content, finishReason: result.finishReason, usage: result.usage, warnings: result.warnings, providerMetadata: result.providerMetadata, response: result.response };
          } else {
            const parts = await collectGatewayStream((await gateway.client()("compatible").doStream(options)).stream);
            assertNativeOptionStream(parts);
            assert.equal(parts.filter(part => part.type === "text-delta").map(part => part.delta).join(""), "hello from fake compatible stream");
            publicResponse = parts;
          }
          assert.equal(fake.requests.length, before + 1, `${implementation} ${mode} invokes compatible inference once`);
          const native = fake.requests.at(-1)!;
          assert.equal(native.body.model, "backend-private");
          assert.equal(native.body.stream ?? false, mode === "stream");
          assert.equal(singleHeader(native.headers.authorization), "Bearer integration-compatible-key");
          for (const value of [mcpURL, mcpToken, "foreign-mcp", "mcpServers", "mcp_servers", "authorizationToken"]) {
            assert.ok(!JSON.stringify({ native, publicResponse }).includes(value));
          }
          assert.equal(mcpInvocations, 0);
        }
      }
      await observer.waitForGenerations(4);
      const metrics = await gateway.metrics();
      await gateway.stop();
      const captured = JSON.stringify({ metrics, logs: gateway.stderr, generations: observer.generations });
      for (const value of [mcpURL, mcpToken, "foreign-mcp", "mcpServers", "mcp_servers", "authorizationToken"]) {
        assert.ok(!captured.includes(value));
      }
      assert.equal(observer.generations.length, 4);
      assert.deepEqual(observer.violations, []);
      assert.deepEqual(fake.violations, []);
      assert.equal(mcpInvocations, 0);
    } finally {
      await settleCleanup(
        ...(resources ? [() => resources![1].stop(), () => resources![0].stop()] : []),
        () => observer.stop(),
        async () => { mcp.closeAllConnections(); await new Promise<void>((resolve, reject) => mcp.close(error => error ? reject(error) : resolve())); },
      );
    }
  });
  it("discovers, invokes, and streams usage without exposing private configuration", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const rawDiscoveryResponse = await fetch(`${gateway.baseURL}/config`, {
        headers: { Authorization: `Bearer ${TEST_TOKEN}` },
      });
      assert.equal(rawDiscoveryResponse.status, 200);
      const rawDiscovery = await rawDiscoveryResponse.text();
      for (const privateValue of ["GATEWAY_TEST_COMPATIBLE_KEY", "integration-compatible-key", fake.url]) {
        assert.ok(!rawDiscovery.includes(privateValue));
      }
      assert.deepEqual(JSON.parse(rawDiscovery).models[0].gateway, { aliases: ["compatible"], primary: { providerInstance: "compatible-primary", provider: "compatible-backend", providerModelId: "backend-private" }, fallbacks: [] });
      const client = gateway.client();
      const metadata = await client.getAvailableModels();
      assert.deepEqual(metadata.models.map((model) => model.id), ["grafana/compatible"]);
      const result = await client("grafana/compatible").doGenerate({
        prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }],
        maxOutputTokens: 32,
      });
      assert.deepEqual(result.content, [{ type: "text", text: "hello from fake compatible" }]);

      const stream = await client("compatible").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 32,
      });
      const reader = stream.stream.getReader();
      const parts: Array<{ type: string; delta?: string; usage?: { outputTokens?: { total?: number } } }> = [];
      for (;;) {
        const next = await reader.read();
        if (next.done) break;
        parts.push(next.value);
      }
      assert.equal(parts[0]?.type, "stream-start");
      assert.equal(parts.filter((part) => part.type === "text-delta").map((part) => part.delta).join(""), "hello from fake compatible stream");
      assert.equal(parts.find((part) => part.type === "finish")?.usage?.outputTokens?.total, 6);
      assert.equal(await gateway.ready(), true);

      assert.equal(fake.requests.length, 2);
      for (const request of fake.requests) {
        assert.equal(request.body.max_tokens, 32);
        assert.deepEqual(request.body.messages, [{ role: "user", content: request.body.stream === true ? "normal-stream" : "unary" }]);
      }
      assert.deepEqual(fake.requests.at(-1)?.body.stream_options, { include_usage: true });
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("rejects redirects and exposes only attributed native failure summaries", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    const redirectTarget = await FakeCompatible.start();
    try {
      fake.failWithSecret = true;
      const failed = await rawProviderWireRequest(gateway.baseURL, "unary", "compatible");
      assert.ok(failed.status >= 400);
      const publicError = await failed.text();
      assert.equal(fake.requests.length, 1);

      fake.failWithSecret = false;
      fake.redirectTo = redirectTarget.url;
      const redirected = await rawProviderWireRequest(gateway.baseURL, "unary", "compatible");
      assert.ok(redirected.status >= 400);
      const redirectError = await redirected.text();
      assert.equal(redirectTarget.requests.length, 0);
      assert.deepEqual(fake.violations, []);

      const metrics = await gateway.metrics();
      assert.equal(await gateway.ready(), true);
      await gateway.stop();
      const logs = gateway.stderr;
      assertConsumerSecretsAbsent([publicError, redirectError]);
      for (const privateValue of ["provider-secret-response", "compatible-primary", "compatible-backend", "backend-private", "integration-compatible-key", fake.url, redirectTarget.url, TEST_TOKEN]) {
        assert.ok(!metrics.includes(privateValue));
        assert.ok(!logs.includes(privateValue));
      }
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop(), () => redirectTarget.stop());
    }
  });

  it("cancels an established compatible stream when the client aborts", async () => {
    const [fake, gateway] = await startCompatibleGateway();
    try {
      const result = await gateway.client()("compatible").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "silent-abort" }] }],
        maxOutputTokens: 32,
      });
      const reader = result.stream.getReader();
      const first = await reader.read();
      assert.equal(first.done, false);
      assert.equal(first.value?.type, "stream-start");
      await reader.cancel("test abort");
      await fake.waitForCancellation("silent-abort");
      assert.equal(await gateway.ready(), true);
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });
});

describe("custom content through the authenticated command", () => {
  const compactionMetadata = { openai: { type: "compaction", itemId: "cmp_1", encryptedContent: "ENC" } };
  const fallbackMetadata = { anthropic: { type: "fallback", from: { model: "claude-a" }, to: { model: "claude-b" } } };
  const customParts = (parts: readonly any[]) => parts.filter((part) => part.type === "custom").map(({ type, kind, providerMetadata }) => ({ type, kind, providerMetadata }));
  const replay = (kind: `${string}.${string}`, metadata: Record<string, unknown>, text: string, providerOptions?: Record<string, unknown>): LanguageModelV4CallOptions => ({
    prompt: [
      { role: "user", content: [{ type: "text", text }] },
      { role: "assistant", content: [{ type: "text", text: "earlier" }, { type: "custom", kind, providerOptions: metadata as any }] },
      { role: "user", content: [{ type: "text", text: "continue" }] },
    ],
    providerOptions: providerOptions as any,
  });
  const lastBody = (fake: { requests: FakeRequest[] }) => fake.requests.at(-1)!.body as any;

  for (const route of ["direct", "fallback"] as const) {
    it(`round-trips OpenAI compaction through both clients on the ${route} route`, async () => {
      const primary = await FakeOpenAI.start();
      const secondary = route === "fallback" ? await FakeOpenAI.start() : undefined;
      primary.failWithSecret = route === "fallback";
      const serving = secondary ?? primary;
      let gateway: GatewayProcess | undefined;
      try {
        gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", openAIConfig(primary.url, secondary?.url));
        const model = gateway.client()("openai");
        const config = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "openai" };
        const prompt = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "wp112-compaction" }] }] };

        const tsUnary = await model.doGenerate(prompt);
        const tsStream = await collectGatewayStream((await model.doStream(prompt)).stream);
        const goUnary = await captureGoClient(goClientBinaryPath, { ...config, mode: "generate", options: prompt });
        const goStream = await captureGoClient(goClientBinaryPath, { ...config, mode: "stream", options: prompt });
        assert.equal(goUnary.error, undefined);
        assert.equal(goStream.error, undefined);
        const expected = [{ type: "custom", kind: "openai.compaction", providerMetadata: compactionMetadata }];
        for (const parts of [tsUnary.content, tsStream, goUnary.result.content, goStream.parts]) assert.deepEqual(customParts(parts), expected);

        const replayed = new Map<string, unknown>();
        for (const store of [true, false]) {
          const options = replay("openai.compaction", compactionMetadata, "wp112-history", { openai: { store } });
          await model.doGenerate(options);
          const tsInput = lastBody(serving).input;
          const go = await captureGoClient(goClientBinaryPath, { ...config, mode: "generate", options });
          assert.equal(go.error, undefined);
          assert.deepEqual(lastBody(serving).input, tsInput);
          replayed.set(String(store), tsInput);
          const stream = await captureGoClient(goClientBinaryPath, { ...config, mode: "stream", options });
          assert.equal(stream.error, undefined);
          assert.deepEqual(lastBody(serving).input, tsInput);
        }
        assert.deepEqual((replayed.get("true") as any[]).filter((item) => item.type === "item_reference"), [{ type: "item_reference", id: "cmp_1" }]);
        assert.deepEqual((replayed.get("false") as any[]).filter((item) => item.type === "compaction"), [{ type: "compaction", id: "cmp_1", encrypted_content: "ENC" }]);
        assert.deepEqual(primary.violations, []);
        assert.deepEqual(secondary?.violations ?? [], []);
      } finally { await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => primary.stop(), () => secondary?.stop() ?? Promise.resolve()); }
    });
  }

  it("skips OpenAI compaction history for OpenAI-compatible candidates, direct and after fallback", async () => {
    for (const route of ["direct", "fallback"] as const) {
      const openai = await FakeOpenAI.start();
      const compatible = await FakeCompatible.start();
      openai.failWithSecret = true;
      let gateway: GatewayProcess | undefined;
      try {
        const config = route === "direct"
          ? compatibleConfig(compatible.url)
          : `providers:\n  openai-primary:\n    type: openai\n    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY\n    baseURL: ${openai.url}/v1\n  compatible-secondary:\n    type: openai-compatible\n    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY\n    baseURL: ${compatible.url}/v1\n    providerName: compatible-backend\nmodels:\n  grafana/compatible:\n    name: Grafana Compatible\n    description: Integration model\n    primary:\n      provider: openai-primary\n      model: backend-private\n    fallback:\n      - provider: compatible-secondary\n        model: backend-private\n    aliases:\n      - compatible\n`;
        gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
        const options = replay("openai.compaction", compactionMetadata, "wp112-history normal-stream");
        const goConfig = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "compatible" };
        await gateway.client()("compatible").doGenerate(options);
        const tsMessages = lastBody(compatible).messages;
        const go = await captureGoClient(goClientBinaryPath, { ...goConfig, mode: "generate", options });
        assert.equal(go.error, undefined);
        assert.deepEqual(lastBody(compatible).messages, tsMessages);
        await collectGatewayStream((await gateway.client()("compatible").doStream(options)).stream);
        assert.deepEqual(lastBody(compatible).messages, tsMessages);
        assert.deepEqual(tsMessages.map((message: any) => message.role), ["user", "assistant", "user"]);
        assert.equal(tsMessages[1].content, "earlier");
        assert.ok(!JSON.stringify(compatible.requests).includes("ENC"), route);
        assert.deepEqual(compatible.violations, []);
      } finally { await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => openai.stop(), () => compatible.stop()); }
    }
  });

  it("returns and replays the Anthropic fallback marker through both clients (format-conversion evidence)", async () => {
    const [fake, gateway] = await startGateway();
    try {
      const model = gateway.client()("assistant");
      const config = { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant" };
      const prompt = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "wp112-fallback-marker" }] }], maxOutputTokens: 64 };
      const tsUnary = await model.doGenerate(prompt);
      const tsStream = await collectGatewayStream((await model.doStream(prompt)).stream);
      const goUnary = await captureGoClient(goClientBinaryPath, { ...config, mode: "generate", options: prompt });
      const goStream = await captureGoClient(goClientBinaryPath, { ...config, mode: "stream", options: prompt });
      assert.equal(goUnary.error, undefined);
      assert.equal(goStream.error, undefined);
      const expected = [{ type: "custom", kind: "anthropic.fallback", providerMetadata: fallbackMetadata }];
      for (const parts of [tsUnary.content, goUnary.result.content]) assert.deepEqual(customParts(parts), expected);
      for (const parts of [tsStream, goStream.parts]) assert.deepEqual(customParts(parts), [
        { type: "custom", kind: "anthropic.message_start", providerMetadata: { anthropic: { id: "msg_fallback", model: "backend-private", usage: { input_tokens: 2, output_tokens: 0 } } } },
        ...expected,
      ]);
      for (const metadata of [tsUnary.providerMetadata, goUnary.result.providerMetadata, finishMetadata(tsStream), finishMetadata(goStream.parts)]) {
        assert.deepEqual(selectedAttempt(metadata), { provider: "anthropic", modelId: "backend-private", servedModelId: "claude-b", providerInstance: "anthropic-primary", outcome: "selected" });
      }

      const history = { ...replay("anthropic.fallback", fallbackMetadata, "history"), maxOutputTokens: 64 };
      await model.doGenerate(history);
      const tsMessages = lastBody(fake).messages;
      const go = await captureGoClient(goClientBinaryPath, { ...config, mode: "generate", options: history });
      assert.equal(go.error, undefined);
      assert.deepEqual(lastBody(fake).messages, tsMessages);
      const assistant = tsMessages[1].content;
      assert.deepEqual(assistant.map((part: any) => part.type), ["text", "fallback"]);
      assert.deepEqual(assistant[1], { type: "fallback", from: { model: "claude-a" }, to: { model: "claude-b" } });
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });
});

it("records two native ProviderWire exchanges per selected SDK and rejects corrupt evidence", async () => {
  const root = resolve(AI_GATEWAY_ROOT, "../test/conformance");
  const { rows } = discoverMatrix(root, { scenario: "anthropic/recorded/parallel-tool-calls" });
  assert.equal(rows.length, 2);
  const selected = rows.map((row, index) => ({ ...row, callerID: BigInt(index) }));
  const signal = AbortSignal.timeout(180_000);
  const bundle = nodeProcess.env.AI_GATEWAY_CI_BUILD_DIR;
  const binary = bundle ? join(bundle, "binaries", "gateway-client") : join(buildDirectory, "conformance-gateway-client");
  if (!bundle) await command("go", ["build", "-mod=readonly", "-tags", "conformance", "-o", binary, "./cmd/gateway-client"], { cwd: root, signal, timeout: 120_000 });
  const fixture = loadReplayFixture(rows[0]);
  let reject = false;
  const replay = await startReplayServer("anthropic", "127.0.0.1", request => {
    if (reject) throw new Error("replay request rejected for control");
    assert.equal(request.method, "POST");
    assert.equal(request.url, "/v1/messages");
    assert.equal(request.headers["x-api-key"], "integration-anthropic-key");
  });
  let gateway: GatewayProcess | undefined;
  try {
    const host = gateway = await GatewayProcess.start(binaryPath, replay.url, [], {}, "access-token", undefined, undefined, loadConfig(rows[0].dir).model);
    const evidence = new Map<string, Awaited<ReturnType<typeof executeWireRow>>>();
    const execute = (selection: typeof selected) => runMatrix<typeof selected[number], Stage>(selection, {
      signal, stage: "harness",
      attempt: async (row, execution) => {
        const capture = await executeWireRow(row, execution, binary, signal, () => {
          let session: ReturnType<typeof replay.activate> | undefined;
          return {
            baseURL: host.baseURL, token: TEST_TOKEN, modelID: "assistant",
            activate: async () => { session = replay.activate(row.id, fixture); },
            deactivate: async () => {
              assert.ok(session, "missing active replay session");
              replay.deactivate();
              return structuredClone(session);
            },
          };
        });
        return result => { evidence.set(result.id, capture); };
      },
    });
    const run = await execute(selected);
    assert.deepEqual(run.errors, []);
    assert.deepEqual(run.rows.map(row => row.callerID), [0n, 1n]);
    for (const row of run.rows) {
      assert.equal(row.invoked, true, row.id);
      assert.equal(row.outcome, "passed", `${row.id}: ${row.errors.join("\n")}`);
      const actual = evidence.get(row.id);
      assert.ok(actual?.capture, row.id);
      assert.ok("requests" in actual, `${row.id}: native replay evidence is unavailable`);
      assert.equal(actual.requestCount, 2);
      assert.equal(actual.requests.length, 2);
      const corrupt = structuredClone(actual.requests);
      const original = corrupt[1].bodyJSON;
      corrupt[1].bodyJSON = original.replace(/("tool_use_id"\s*:\s*")[^"]+/, "$1wrong-tool-id");
      assert.notEqual(corrupt[1].bodyJSON, original);
      const compare = (requests: typeof actual.requests, capture = actual.capture) => compareWireCapture(binary, row, capture, requests, signal);
      assert.match((await compare(corrupt)).join("\n"), /wrong-tool-id/);
      assert.match((await compare(actual.requests.slice(0, 1))).join("\n"), /request count mismatch: expected 2, got 1/);
      assert.match((await compare([...actual.requests, actual.requests[1]])).join("\n"), /request count mismatch: expected 2, got 3/);
      assert.notDeepEqual(await compare(actual.requests, { ...actual.capture, chunks: [] }), []);
    }
    reject = true;
    const { rows: [failed] } = await execute(selected.slice(0, 1));
    assert.equal(failed.invoked, true);
    assert.equal(failed.stage, "harness");
    assert.equal(failed.outcome, "failed");
    assert.match(failed.errors.join("\n"), /replay request rejected for control/);
    assert.match(failed.errors.join("\n"), /request count mismatch: expected 2, got 0/);
    const rejected = evidence.get(failed.id);
    assert.ok(rejected && "requests" in rejected, "rejected request evidence is unavailable");
    assert.ok(rejected.requestCount > 0, "the replay must observe a rejected arrival");
    assert.deepEqual(rejected.requests, []);
    assert.deepEqual(replay.stray, []);
  } finally {
    await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => replay.close());
  }
});

describe("Anthropic server-side fallback through the authenticated command", () => {
  const chain = [{ model: "claude-b", max_tokens: 2048, thinking: { type: "disabled" } }];
  const cases = [
    { name: "chain", fallbacks: chain, beta: "server-side-fallback-2026-06-01" },
    { name: "default", fallbacks: "default", beta: "server-side-fallback-2026-07-01" },
  ] as const;

  it("forwards configured server-side fallback within the candidate policy and refuses the rest through both clients", async () => {
    const fake = await FakeAnthropic.start();
    let gateway: GatewayProcess | undefined;
    try {
      const policy = "      serverFallbacks:\n        models: [claude-b]\n        allowDefault: true\n";
      gateway = await GatewayProcess.start(binaryPath, fake.url, [], {}, "access-token", anthropicConfig(fake.url).replace("      model: backend-private\n", "      model: backend-private\n" + policy));
      const model = gateway.client()("assistant");
      for (const tc of cases) {
        const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], maxOutputTokens: 64, providerOptions: { anthropic: { fallbacks: tc.fallbacks } } };
        for (const mode of ["generate", "stream"] as const) {
          const before = fake.requests.length;
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options });
          assert.equal(go.error, undefined, tc.name);
          if (mode === "generate") await model.doGenerate(options); else await collectGatewayStream((await model.doStream(options)).stream);
          assert.equal(fake.requests.length, before + 2);
          for (const request of fake.requests.slice(before)) {
            assert.deepEqual(request.body.fallbacks, tc.fallbacks);
            assert.ok(singleHeader(request.headers["anthropic-beta"])!.split(",").includes(tc.beta));
          }
        }
      }
      const refused: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }], providerOptions: { anthropic: { fallbacks: [{ model: "claude-unallowed" }] } } };
      const before = fake.requests.length;
      for (const mode of ["generate", "stream"] as const) {
        const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "assistant", mode, options: refused });
        assert.equal(go.error?.statusCode, 400);
        assert.ok(!JSON.stringify(go).includes("claude-unallowed"));
        await assert.rejects(async () => mode === "generate" ? await model.doGenerate(refused) : await model.doStream(refused), (error: unknown) => GatewayInvalidRequestError.isInstance(error));
      }
      assert.equal(fake.requests.length, before);
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), () => fake.stop()); }
  });

  it("forwards BYOK server-side fallback without a policy and reports the served model through both clients", async () => {
    const [fake, gateway] = await startCloudGateway();
    try {
      const model = gateway.client()(BYOK_MODEL);
      for (const tc of cases) {
        for (const text of ["normal-stream", "wp112-fallback-marker"]) {
          const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text }] }], maxOutputTokens: 64, providerOptions: { ...BYOK_OPTIONS, anthropic: { fallbacks: tc.fallbacks } } };
          for (const mode of ["generate", "stream"] as const) {
            const before = fake.requests.length;
            const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: BYOK_MODEL, mode, options });
            assert.equal(go.error, undefined, `${tc.name} ${text} ${mode}`);
            const ts = mode === "generate" ? (await model.doGenerate(options)).providerMetadata : finishMetadata(await collectGatewayStream((await model.doStream(options)).stream));
            const goMetadata = mode === "generate" ? go.result.providerMetadata : finishMetadata(go.parts);
            assert.equal(fake.requests.length, before + 2);
            for (const request of fake.requests.slice(before)) {
              assert.equal(request.apiKey, "request-only-key");
              assert.deepEqual(request.body.fallbacks, tc.fallbacks);
              assert.ok(singleHeader(request.headers["anthropic-beta"])!.split(",").includes(tc.beta));
            }
            const served = text === "wp112-fallback-marker" ? { servedModelId: "claude-b" } : {};
            for (const metadata of [ts, goMetadata]) {
              assert.deepEqual(selectedAttempt(metadata), { provider: "anthropic", modelId: "request-only-native", ...served, outcome: "selected" });
            }
          }
        }
      }
      assert.deepEqual(fake.violations, []);
    } finally { await settleCleanup(() => gateway.stop(), () => fake.stop()); }
  });
});

describe("recorded Anthropic server-side fallback through the Gateway command", () => {
  const fixtures = [
    { name: "server-side-fallback-chain", policy: "      serverFallbacks:\n        models: [claude-opus-4-8]\n", otherPolicy: "      serverFallbacks:\n        allowDefault: true\n" },
    { name: "server-side-fallback-default", policy: "      serverFallbacks:\n        allowDefault: true\n", otherPolicy: "      serverFallbacks:\n        models: [claude-opus-4-8]\n" },
  ] as const;
  const fixtureDir = (name: string) => resolve(import.meta.dirname, "../../../test/conformance/anthropic/recorded", name);
  let gateway: GatewayProcess;
  const backends = new Map<string, RecordedAnthropicBackend>();

  before(async () => {
    for (const fixture of fixtures) backends.set(fixture.name, await RecordedAnthropicBackend.start(join(fixtureDir(fixture.name), "input.chunks.txt")));
    const route = (id: string, instance: string, policy = "") => `  recorded/${id}:\n    name: Recorded\n    primary:\n      provider: ${instance}\n      model: claude-opus-5\n${policy}`;
    const variants = ["allowed", "none", "other"] as const;
    const catalog = "providers:\n" + fixtures.flatMap(fixture => variants.map(variant => `  ${fixture.name}-${variant}:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${backends.get(fixture.name)!.url}\n`)).join("")
      + "models:\n" + fixtures.map(fixture => route(`${fixture.name}-allowed`, `${fixture.name}-allowed`, fixture.policy) + route(`${fixture.name}-none`, `${fixture.name}-none`) + route(`${fixture.name}-other`, `${fixture.name}-other`, fixture.otherPolicy)).join("");
    gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", catalog);
  });

  after(async () => {
    await settleCleanup(() => gateway?.stop() ?? Promise.resolve(), ...[...backends.values()].map(backend => () => backend.stop()));
  });

  for (const fixture of fixtures) {
    it(`replays unchanged ${fixture.name} through both clients under an allowing policy`, async () => {
      const dir = fixtureDir(fixture.name);
      const cfg = loadConfig(dir);
      const lines = (name: string) => readFileSync(join(dir, name), "utf8").trim().split("\n").map(line => JSON.parse(line));
      const expectedChunks = lines("expected.jsonl");
      const expectedRequests = readFileSync(join(dir, "expected-requests.jsonl"), "utf8");
      const backend = backends.get(fixture.name)!;
      const before = backend.requests.length;
      const modelID = `recorded/${fixture.name}-allowed`;
      const result = streamText({ model: gateway.client()(modelID), prompt: cfg.prompt!, providerOptions: cfg.providerOptions as LanguageModelV4CallOptions["providerOptions"], stopWhen: isStepCount(1), maxRetries: 0, _internal: { generateId: mockId("id") } });
      const chunks = [];
      for await (const chunk of result.toUIMessageStream()) chunks.push(JSON.parse(JSON.stringify(chunk)));
      assert.deepEqual(chunks, expectedChunks);
      const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode: "recorded-ui", instructions: "", steps: 1, toolResults: {}, options: { prompt: [{ role: "user", content: [{ type: "text", text: cfg.prompt }] }], providerOptions: cfg.providerOptions, tools: [] } });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.chunks, expectedChunks);
      const requests = backend.requests.slice(before).map(request => normalizeRequestSnapshot("anthropic", request, request.body));
      const expectedCount = expectedRequests.trim().split("\n").length;
      assert.equal(requests.length, expectedCount * 2);
      const snapshotDir = mkdtempSync(join(tmpdir(), "gateway-server-fallback-replay-"));
      try {
        for (const [client, snapshots] of [["typescript", requests.slice(0, expectedCount)], ["go", requests.slice(expectedCount)]] as const) {
          const path = join(snapshotDir, `${client}.jsonl`);
          writeRequestSnapshots(path, snapshots);
          assert.equal(readFileSync(path, "utf8"), expectedRequests, `${client} native request snapshots`);
        }
      } finally {
        rmSync(snapshotDir, { recursive: true, force: true });
      }
    });

    it(`refuses ${fixture.name} through both clients without an allowing policy`, async () => {
      const cfg = loadConfig(fixtureDir(fixture.name));
      const options: LanguageModelV4CallOptions = { prompt: [{ role: "user", content: [{ type: "text", text: cfg.prompt! }] }], providerOptions: cfg.providerOptions as LanguageModelV4CallOptions["providerOptions"] };
      const backend = backends.get(fixture.name)!;
      const before = backend.requests.length;
      for (const modelID of [`recorded/${fixture.name}-none`, `recorded/${fixture.name}-other`]) {
        for (const mode of ["generate", "stream"] as const) {
          const go = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID, mode, options });
          assert.equal(go.error?.statusCode, 400, modelID);
          const model = gateway.client()(modelID);
          await assert.rejects(async () => mode === "generate" ? await model.doGenerate(options) : await model.doStream(options), (error: unknown) => GatewayInvalidRequestError.isInstance(error));
        }
      }
      assert.equal(backend.requests.length, before);
    });
  }
});

function finishMetadata(parts: unknown[]): unknown {
  const finishes = parts.filter(part => (part as { type: string }).type === "finish") as Array<{ providerMetadata?: unknown }>;
  return finishes.at(-1)?.providerMetadata;
}

function selectedAttempt(metadata: unknown): unknown {
  const attempts = (metadata as { gateway?: { execution?: { attempts?: unknown[] } } } | undefined)?.gateway?.execution?.attempts;
  return attempts?.at(-1);
}

class RecordedAnthropicBackend {
  readonly requests: Array<{ method?: string; url?: string; headers: IncomingMessage["headers"]; body: string }> = [];
  private constructor(private readonly server: ReturnType<typeof createServer>, readonly url: string) {}

  static async start(inputPath: string): Promise<RecordedAnthropicBackend> {
    const events = readFileSync(inputPath, "utf8").split("\n").filter(line => line.trim() !== "").map(line => ({ line, type: (JSON.parse(line) as { type: string }).type }));
    let backend: RecordedAnthropicBackend;
    const server = createServer((request, response) => {
      const body: Buffer[] = [];
      request.on("data", (chunk: Buffer) => body.push(chunk));
      request.on("end", () => {
        backend.requests.push({ method: request.method, url: request.url, headers: request.headers, body: Buffer.concat(body).toString("utf8") });
        response.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache" });
        for (const event of events) response.write(`event: ${event.type}\ndata: ${event.line}\n\n`);
        response.end();
      });
    });
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("recorded backend did not bind TCP");
    backend = new RecordedAnthropicBackend(server, `http://127.0.0.1:${address.port}`);
    return backend;
  }

  stop(): Promise<void> {
    return new Promise((resolve, reject) => this.server.close((error) => error ? reject(error) : resolve()));
  }
}

describe("authenticated OpenAI Responses Gateway command", () => {
  it("redacts a native MCP echo in requested raw output only after authentication", async () => {
    const [fake, gateway] = await startOpenAIGateway();
    const authorization = "synthetic-mcp-token";
    const header = "synthetic-mcp-header";
    const serverURL = "https://mcp.example.test/tools?api_key=synthetic-mcp-query&region=eu";
    const options: LanguageModelV4CallOptions = {
      prompt: [{ role: "user", content: [{ type: "text", text: "raw echo" }] }],
      includeRawChunks: true,
      tools: [{ type: "provider", id: "openai.mcp", name: "docs", args: { serverLabel: "docs", serverUrl: serverURL, authorization, headers: { "X-MCP-Key": header } } }],
    };
    try {
      await assert.rejects(async () => gateway.client("invalid-test-token")("openai").doStream(options), { statusCode: 401 });
      assert.equal(fake.requests.length, 0);

      const { stream } = await gateway.client()("openai").doStream(options);
      const parts = await collectGatewayStream(stream);
      const raw = parts.flatMap(part => part.type === "raw" && "rawValue" in part ? [part.rawValue as { type: string; response?: { tools: unknown } }] : []);
      const native = fake.requests[0]?.body.tools as Array<Record<string, unknown>>;
      assert.equal(native[0]?.authorization, authorization);
      assert.deepEqual(native[0]?.headers, { "X-MCP-Key": header });
      assert.equal(native[0]?.server_url, serverURL);
      assert.deepEqual(raw.find(event => event.type === "response.created")?.response?.tools, [
        { type: "mcp", server_label: "docs", require_approval: "never", headers: null, server_url: "https://mcp.example.test/tools?region=eu" },
      ]);
      assert.doesNotMatch(JSON.stringify(parts), /synthetic-mcp-/);
      assert.equal(parts.at(-1)?.type, "finish");
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("preserves native source/display and response identity separately from canonical operator identity", async () => {
    const [fake,gateway]=await startOpenAIGateway();
    fake.sources=true;
    try {
      const options={prompt:[{role:"user" as const,content:[{type:"text" as const,text:"sources"}]}],maxOutputTokens:32};
      const expected=[
        {type:"source",sourceType:"url",url:"https://public.example",title:"Public citation"},
        {type:"source",sourceType:"document",mediaType:"application/octet-stream",title:"native-file-sk-application",filename:"native-file-sk-application",providerMetadata:{openai:{type:"file_path",fileId:"native-file-sk-application",index:0}}},
      ];
      const nativeSources = (parts: any[]) => parts.filter(part => part.type === "source").map(({ id, text, ...part }) => {
        assert.match(id, /^aitxt-[0-9a-f]{24}$/);
        return part;
      });
      const unary=await gateway.client()("openai").doGenerate(options);
      assert.deepEqual(nativeSources(unary.content),expected);
      assert.deepEqual((unary.response?.body as any).response, { id: "resp_test", modelId: "backend-private", timestamp: "1970-01-01T00:00:01Z" });
      assert.equal(unary.response?.id, undefined); assert.equal(unary.response?.modelId, undefined);
      const streamed=await gateway.client()("openai").doStream(options);
      const parts:unknown[]=[];
      const reader=streamed.stream.getReader();
      for (;;) {const next=await reader.read();if(next.done)break;parts.push(next.value);}
      assert.deepEqual(nativeSources(parts),[expected[1],expected[0]]);
      assert.deepEqual(parts.find((part:any)=>part.type==="response-metadata"), { type: "response-metadata", id: "resp_test", modelId: "backend-private", timestamp: new Date("1970-01-01T00:00:01Z") });
      const config={baseURL:gateway.baseURL,serviceAccountToken:TEST_TOKEN,modelID:"openai",options};
      const goUnary=await captureGoClient(goClientBinaryPath,{...config,mode:"generate"});
      assert.equal(goUnary.error,undefined);
      assert.deepEqual(nativeSources(goUnary.result.content),expected);
      assert.deepEqual(goUnary.result.response.body.response, (unary.response?.body as any).response);
      assert.equal(goUnary.result.response.modelId, undefined);
      const goStream=await captureGoClient(goClientBinaryPath,{...config,mode:"stream"});
      assert.equal(goStream.error,undefined);
      assert.deepEqual(nativeSources(goStream.parts),[expected[1],expected[0]]);
      assert.deepEqual(goStream.parts.find((part:any)=>part.type==="response-metadata"), { type: "response-metadata", id: "resp_test", modelId: "backend-private", timestamp: "1970-01-01T00:00:01.000Z" });
      const metrics=await gateway.metrics();
      for (const privateValue of ["native-file-sk-application","Public citation","https://public.example", "backend-private", "resp_test"]) {
        assert.ok(!gateway.stderr.includes(privateValue));
        assert.ok(!metrics.includes(privateValue));
      }
      assert.deepEqual(fake.violations,[]);
    } finally {await settleCleanup(()=>gateway.stop(),()=>fake.stop());}
  });
  it("discovers, invokes, and streams usage without exposing private configuration", async () => {
    const [fake, gateway] = await startOpenAIGateway();
    try {
      const rawDiscoveryResponse = await fetch(`${gateway.baseURL}/config`, {
        headers: { Authorization: `Bearer ${TEST_TOKEN}` },
      });
      assert.equal(rawDiscoveryResponse.status, 200);
      const rawDiscovery = await rawDiscoveryResponse.text();
      for (const privateValue of ["GATEWAY_TEST_OPENAI_KEY", "integration-openai-key", fake.url]) {
        assert.ok(!rawDiscovery.includes(privateValue));
      }
      assert.deepEqual(JSON.parse(rawDiscovery).models[0].gateway, { aliases: ["openai"], primary: { providerInstance: "openai-primary", provider: "openai", providerModelId: "backend-private" }, fallbacks: [] });
      const client = gateway.client();
      const result = await client("grafana/openai").doGenerate({
        prompt: [{ role: "user", content: [{ type: "text", text: "unary" }] }],
        maxOutputTokens: 32,
      });
      assert.deepEqual(result.content, [{ type: "text", text: "hello from fake openai", providerMetadata: { openai: { itemId: "msg_test" } } }]);

      const stream = await client("openai").doStream({
        prompt: [{ role: "user", content: [{ type: "text", text: "normal-stream" }] }],
        maxOutputTokens: 32,
      });
      const reader = stream.stream.getReader();
      const parts: Array<{ type: string; delta?: string; usage?: { outputTokens?: { total?: number } } }> = [];
      for (;;) {
        const next = await reader.read();
        if (next.done) break;
        parts.push(next.value);
      }
      assert.equal(parts.filter((part) => part.type === "text-delta").map((part) => part.delta).join(""), "hello from fake openai stream");
      assert.equal(parts.find((part) => part.type === "finish")?.usage?.outputTokens?.total, 6);

      assert.equal(fake.requests.length, 2);
      for (const request of fake.requests) {
        assert.equal(request.body.max_output_tokens, 32);
      }
      assert.deepEqual(fake.violations, []);
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop());
    }
  });

  it("exposes attributed native failures and rejects redirects", async () => {
    const [fake, gateway] = await startOpenAIGateway();
    const redirectTarget = await FakeOpenAI.start();
    try {
      fake.failWithSecret = true;
      const failed = await rawProviderWireRequest(gateway.baseURL, "unary", "openai");
      assert.ok(failed.status >= 400);
      const publicError = await failed.text();
      assert.equal(fake.requests.length, 1);

      fake.failWithSecret = false;
      fake.redirectTo = redirectTarget.url;
      const redirected = await rawProviderWireRequest(gateway.baseURL, "unary", "openai");
      assert.ok(redirected.status >= 400);
      const redirectError = await redirected.text();
      assert.equal(redirectTarget.requests.length, 0);
      assert.deepEqual(fake.violations, []);

      const metrics = await gateway.metrics();
      assert.equal(await gateway.ready(), true);
      await gateway.stop();
      const logs = gateway.stderr;
      assertConsumerSecretsAbsent([publicError, redirectError]);
      for (const privateValue of ["provider-secret-response", "openai-primary", "backend-private", "integration-openai-key", fake.url, redirectTarget.url, TEST_TOKEN]) {
        assert.ok(!metrics.includes(privateValue));
        assert.ok(!logs.includes(privateValue));
      }
    } finally {
      await settleCleanup(() => gateway.stop(), () => fake.stop(), () => redirectTarget.stop());
    }
  });
});

type RoutedOutcome = { status?: number; metadata?: any; error?: any };

// routedCall sends one call with gateway controls through one client and
// returns its status and raw provider metadata. Go sends the controls as typed
// GatewayOptions.
async function routedCall(gateway: GatewayProcess, language: "go" | "typescript", mode: "generate" | "stream", modelID: string, controls: Record<string, unknown>): Promise<RoutedOutcome> {
  const base = { prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: "normal-stream" }] }], maxOutputTokens: 32 };
  if (language === "go") {
    const result = await captureGoClient(goClientBinaryPath, { mode, modelID, options: base, gatewayOptions: controls, baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN });
    if (result.error !== undefined) return { status: result.error.statusCode, metadata: result.error.apiError?.data?.providerMetadata, error: result.error };
    if (mode === "generate") return { metadata: result.result.providerMetadata };
    return { metadata: result.partMetadata.at(-1) };
  }
  const model = gateway.client()(modelID);
  const options: LanguageModelV4CallOptions = { ...base, providerOptions: { gateway: controls as any }, abortSignal: AbortSignal.timeout(5_000) };
  try {
    if (mode === "generate") return { metadata: (await model.doGenerate(options)).providerMetadata };
    const parts = await collectGatewayStream((await model.doStream(options)).stream);
    assert.equal(parts.at(-1)?.type, "finish");
    return { metadata: (parts.at(-1) as any).providerMetadata };
  } catch (error: any) {
    return { status: error.statusCode, metadata: error.cause?.data?.providerMetadata, error };
  }
}

// assertRouted checks a client's attempts and routing against the expected
// per-model provider sequence.
function assertRouted(outcome: RoutedOutcome, label: string, expected: { requested: string; canonical?: string; models: Array<{ modelId: string; canonical?: string; attempts: Array<[string, boolean, number?]> }> }) {
  const routing = outcome.metadata?.gateway?.routing;
  const attempts = expected.models.flatMap((model) => model.attempts);
  const selected = attempts.find(([, success]) => success);
  assert.deepEqual(routing, {
    originalModelId: expected.requested,
    ...(expected.canonical === undefined ? {} : { canonicalSlug: expected.canonical }),
    resolvedProvider: attempts[0]![0],
    ...(selected === undefined ? {} : { finalProvider: selected[0] }),
    modelAttemptCount: expected.models.length,
    totalProviderAttemptCount: attempts.length,
    modelAttempts: expected.models.map((model) => ({
      modelId: model.modelId,
      ...(model.canonical === undefined ? {} : { canonicalSlug: model.canonical }),
      success: model.attempts.some(([, success]) => success),
      providerAttemptCount: model.attempts.length,
      providerAttempts: model.attempts.map(([provider, success, statusCode]) => ({ provider, success, ...(statusCode === undefined ? {} : { statusCode }) })),
    })),
  }, label);
  assert.deepEqual(outcome.metadata.gateway.execution.attempts.map((attempt: { provider: string; outcome: string }) => [attempt.provider, attempt.outcome === "selected"]), attempts.map(([provider, success]) => [provider, success]), label);
}

// goRoutedCases are the routing cases also sent through the Go client: one
// routed success and one diagnostic per access mode. The request-body
// differential proves the rest of its typed GatewayOptions encoding.
const goRoutedCases = new Set(["request fallback model", "unknown fallback model", "cross-provider fallback model", "fallback provider without accounts"]);

describe("request routing through both clients (fake native providers)", () => {
  it("routes configured requests with models, order and only, and refuses invalid controls before provider calls", async () => {
    const first = await FakeAnthropic.start();
    const backup = await FakeOpenAI.start();
    const second = await FakeAnthropic.start();
    const config = `providers:
  anthropic-one:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${first.url}
  openai-one:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${backup.url}/v1
  anthropic-two:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${second.url}
models:
  route-a:
    name: Route A
    aliases: [alias-a]
    primary:
      provider: anthropic-one
      model: backend-private
  route-b:
    name: Route B
    primary:
      provider: openai-one
      model: backend-private
    fallback:
      - provider: anthropic-two
        model: backend-private
`;
    let gateway: GatewayProcess | undefined;
    const fail = (fake: FakeAnthropic | FakeOpenAI, status?: number) => { fake.keyFailures = new Map(status === undefined ? [] : [[fake.apiKey, status]]); };
    try {
      gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
      const scenarios: Array<{ name: string; modelID: string; controls: Record<string, unknown>; failing: Array<FakeAnthropic | FakeOpenAI>; calls: [number, number, number]; models: Array<{ modelId: string; canonical: string; attempts: Array<[string, boolean, number?]> }> }> = [
        { name: "configured only", modelID: "route-b", controls: {}, failing: [backup], calls: [0, 1, 1],
          models: [{ modelId: "route-b", canonical: "route-b", attempts: [["openai", false, 503], ["anthropic", true]] }] },
        { name: "request fallback model", modelID: "alias-a", controls: { models: ["route-b"] }, failing: [first], calls: [1, 1, 0],
          models: [{ modelId: "alias-a", canonical: "route-a", attempts: [["anthropic", false, 503]] }, { modelId: "route-b", canonical: "route-b", attempts: [["openai", true]] }] },
        { name: "order prefers without filtering", modelID: "route-b", controls: { order: ["anthropic"] }, failing: [second], calls: [0, 1, 1],
          models: [{ modelId: "route-b", canonical: "route-b", attempts: [["anthropic", false, 503], ["openai", true]] }] },
        { name: "only filters before order", modelID: "alias-a", controls: { models: ["route-b"], only: ["openai"], order: ["anthropic"] }, failing: [], calls: [0, 1, 0],
          models: [{ modelId: "route-b", canonical: "route-b", attempts: [["openai", true]] }] },
      ];
      for (const scenario of scenarios) {
        for (const fake of [first, backup, second]) fail(fake, scenario.failing.includes(fake) ? 503 : undefined);
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            if (language === "go" && !goRoutedCases.has(scenario.name)) continue;
            const label = `${scenario.name} ${language} ${mode}`;
            const before = [first, backup, second].map((fake) => fake.requests.length);
            const outcome = await routedCall(gateway, language, mode, scenario.modelID, scenario.controls);
            assert.equal(outcome.status, undefined, label);
            assertRouted(outcome, label, { requested: scenario.modelID, canonical: scenario.modelID === "alias-a" ? "route-a" : "route-b", models: scenario.models });
            assert.deepEqual([first, backup, second].map((fake, i) => fake.requests.length - before[i]!), scenario.calls, label);
            for (const fake of [first, backup, second]) {
              for (const request of fake.requests.slice(before[[first, backup, second].indexOf(fake)]!)) {
                const body = JSON.stringify(request.body);
                for (const absent of ["route-b", "alias-a", '"only"', '"order"']) assert.ok(!body.includes(absent), `${label}: ${absent} reached a provider`);
              }
            }
          }
        }
      }
      for (const fake of [first, backup, second]) fail(fake);
      for (const [name, controls, status, message] of [
        ["unknown fallback model", { models: ["missing"] }, 404, "a providerOptions.gateway.models entry is not an available model"],
        ["backend model as fallback", { models: ["backend-private"] }, 404, "a providerOptions.gateway.models entry is not an available model"],
        ["only excludes every candidate", { only: ["vertex"] }, 400, "providerOptions.gateway.only excludes every candidate"],
        ["malformed controls", { order: "anthropic" }, 400, "providerOptions.gateway models, order and only must be arrays of nonempty strings; conditional models entries are unsupported"],
        ["conditional models entry", { models: [{ model: "route-b", when: { confidenceBelow: 0.5 } }] }, 400, "providerOptions.gateway models, order and only must be arrays of nonempty strings; conditional models entries are unsupported"],
        ["unsupported control", { sort: "ttft" }, 400, "unsupported gateway control; supported controls are models, order and only, plus byok for request credentials"],
        ["request credentials from a configured caller", { byok: { anthropic: [{ apiKey: "dummy-configured-byok" }] } }, 400, "unsupported gateway control; supported controls are models, order and only, plus byok for request credentials"],
      ] as const) {
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            if (language === "go" && !goRoutedCases.has(name)) continue;
            const label = `${name} ${language} ${mode}`;
            const before = [first, backup, second].map((fake) => fake.requests.length);
            const outcome = await routedCall(gateway, language, mode, "alias-a", controls);
            assert.equal(outcome.status, status, label);
            assert.equal(outcome.error.message, message, label);
            assert.equal(outcome.metadata, undefined, label);
            assert.deepEqual([first, backup, second].map((fake, i) => fake.requests.length - before[i]!), [0, 0, 0], label);
          }
        }
      }
      for (const fake of [first, backup, second]) assert.deepEqual(fake.violations, []);
      await gateway.stop();
      assert.ok(!gateway.stderr.includes("dummy-configured-byok"));
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => first.stop(), () => backup.stop(), () => second.stop());
    }
  });

  it("routes Cloud BYOK requests across supplied accounts only, and refuses invalid destinations before provider calls", async () => {
    const configured = await FakeAnthropic.start();
    const anthropic = await FakeAnthropic.start();
    const openai = await FakeOpenAI.start(false);
    anthropic.backendModel = "request-only-native";
    openai.backendModel = "request-fallback-native";
    anthropic.accountKeys = ["byok-anthropic-first", "byok-anthropic-second"];
    openai.accountKeys = ["byok-openai"];
    const proxy = await startNativeProviderProxy({ "api.anthropic.com:443": anthropic.url, "api.openai.com:443": openai.url });
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start(nativeProxyBinaryPath, configured.url, [], nativeProxyEnvironment(proxy.url), "cloud-gateway");
      gateway.nativeProxy = proxy;
      const byok = { anthropic: [{ apiKey: "byok-anthropic-first" }, { apiKey: "byok-anthropic-second" }], openai: [{ apiKey: "byok-openai" }] };
      const marks = () => [anthropic.requests.length, openai.requests.length] as const;
      const keysSince = ([anthropicBefore, openaiBefore]: readonly [number, number]) => [
        ...anthropic.requests.slice(anthropicBefore).map((request) => request.apiKey ?? ""),
        ...openai.requests.slice(openaiBefore).map((request) => (request.apiKey ?? "").replace(/^Bearer /, "")),
      ];
      const scenarios: Array<{ name: string; controls: Record<string, unknown>; failures: Record<string, number>; keys: string[]; models: Array<{ modelId: string; attempts: Array<[string, boolean, number?]> }> }> = [
        { name: "cross-provider fallback model", controls: { byok, models: ["openai/request-fallback-native"] }, failures: { "byok-anthropic-first": 503, "byok-anthropic-second": 503 }, keys: ["byok-anthropic-first", "byok-anthropic-second", "byok-openai"],
          models: [{ modelId: BYOK_MODEL, attempts: [["anthropic", false, 503], ["anthropic", false, 503]] }, { modelId: "openai/request-fallback-native", attempts: [["openai", true]] }] },
        { name: "only skips the requested provider", controls: { byok, models: ["openai/request-fallback-native"], only: ["openai"] }, failures: {}, keys: ["byok-openai"],
          models: [{ modelId: "openai/request-fallback-native", attempts: [["openai", true]] }] },
      ];
      for (const scenario of scenarios) {
        anthropic.keyFailures = new Map(Object.entries(scenario.failures));
        openai.keyFailures = new Map(Object.entries(scenario.failures));
        for (const mode of ["generate", "stream"] as const) {
          for (const language of ["go", "typescript"] as const) {
            if (language === "go" && !goRoutedCases.has(scenario.name)) continue;
            const label = `${scenario.name} ${language} ${mode}`;
            const before = marks();
            const outcome = await routedCall(gateway, language, mode, BYOK_MODEL, scenario.controls);
            assert.equal(outcome.status, undefined, label);
            assertRouted(outcome, label, { requested: BYOK_MODEL, models: scenario.models });
            assert.deepEqual(keysSince(before), scenario.keys, label);
            const encoded = JSON.stringify(outcome.metadata);
            for (const absent of ['"canonicalModelId"', '"providerInstance"', '"canonicalSlug"']) assert.ok(!encoded.includes(absent), `${label}: ${absent}`);
          }
        }
      }
      anthropic.keyFailures = new Map();
      for (const [name, controls, status, message] of [
        ["configured route as fallback", { byok, models: ["route-b"] }, 400, "BYOK requires a supported provider/model selector"],
        ["fallback provider without accounts", { byok: { anthropic: byok.anthropic }, models: ["openai/request-fallback-native"] }, 400, "providerOptions.gateway.byok requires supported provider arrays with valid accounts"],
        ["provider timeouts", { byok, providerTimeouts: { byok: { anthropic: 2_000 } } }, 400, "unsupported gateway control; supported controls are models, order and only, plus byok for request credentials"],
        ["unsupported control", { byok, zeroDataRetention: true }, 400, "unsupported gateway control; supported controls are models, order and only, plus byok for request credentials"],
      ] as const) {
        for (const language of ["go", "typescript"] as const) {
          if (language === "go" && !goRoutedCases.has(name)) continue;
          const label = `${name} ${language}`;
          const before = marks();
          const configuredBefore = configured.requests.length;
          const outcome = await routedCall(gateway, language, "generate", BYOK_MODEL, controls);
          assert.equal(outcome.status, status, label);
          assert.equal(outcome.error.message, message, label);
          assert.deepEqual(keysSince(before), [], label);
          assert.equal(configured.requests.length, configuredBefore, label);
        }
      }
      assert.equal(configured.requests.length, 0, "no configured account served a BYOK caller");
      for (const fake of [anthropic, openai]) assert.deepEqual(fake.violations, []);
      await gateway.stop();
      assertCloudPrivateValuesAbsent(gateway.stderr, ["byok-anthropic-first", "byok-anthropic-second", "byok-openai"]);
    } finally {
      await settleCleanup(...(gateway ? [() => gateway!.stop()] : []), () => proxy.stop(), () => configured.stop(), () => anthropic.stop(), () => openai.stop());
    }
  });
});

const CLOUD_PRIVATE_VALUES = [TEST_TOKEN, INTERNAL_SERVICE];
type HeaderPairs = Array<[string, string]>;
type RawResponse = { status: number; body: string; headers: IncomingMessage["headers"] };

function cloudCall(text: string) {
  return {
    prompt: [{ role: "user" as const, content: [{ type: "text" as const, text }] }],
    maxOutputTokens: 32,
    providerOptions: BYOK_OPTIONS,
    abortSignal: AbortSignal.timeout(5_000),
  };
}

async function collectStream(stream: ReadableStream<{ type: string; delta?: string }>) {
  const reader = stream.getReader();
  const parts: Array<{ type: string; delta?: string }> = [];
  try {
    for (;;) {
      const next = await reader.read();
      if (next.done) return parts;
      parts.push(next.value);
    }
  } finally {
    reader.releaseLock();
  }
}

function assertCloudPrivateValuesAbsent(output: string, values: readonly string[]): void {
  for (const value of values) assert.ok(!output.includes(value), `private value leaked: ${value}`);
}

function rawHTTPRequest(url: string, method: string, headers: HeaderPairs, body = ""): Promise<RawResponse> {
  return new Promise((resolve, reject) => {
    const request = httpRequest(url, {
      method, headers: [["Host", new URL(url).host], ["Connection", "close"], ...headers].flat(),
      signal: AbortSignal.timeout(5_000),
    }, (response) => {
      const chunks: Buffer[] = [];
      response.on("data", (chunk: Buffer) => chunks.push(chunk));
      response.on("error", reject);
      response.on("end", () => resolve({ status: response.statusCode!, headers: response.headers, body: Buffer.concat(chunks).toString() }));
    });
    request.on("error", reject);
    request.end(body);
  });
}

async function startCloudGateway(extraArgs: string[] = [], configuredURL?: string, extraEnv: Record<string, string> = {}, hostArgs: readonly string[] = []): Promise<[FakeAnthropic, GatewayProcess]> {
  const fake = await FakeAnthropic.start();
  fake.backendModel = "request-only-native";
  fake.apiKey = "request-only-key";
  const proxy = await startNativeProviderProxy({ "api.anthropic.com:443": fake.url });
  let gateway: GatewayProcess | undefined;
  try {
    gateway = await GatewayProcess.start(nativeProxyBinaryPath, configuredURL ?? fake.url, extraArgs, { ...nativeProxyEnvironment(proxy.url), ...extraEnv }, "cloud-gateway", undefined, undefined, undefined, undefined, { hostArgs });
    gateway.nativeProxy = proxy;
    return [fake, gateway];
  } catch (error) {
    await settleCleanup(() => fake.stop(), () => proxy.stop(), ...(gateway == null ? [] : [() => gateway!.stop()]));
    throw error;
  }
}

function accountFailureType(status: number): string {
  return status === 401 ? "authentication_error" : "overloaded_error";
}

type BYOKAttemptGateway = {
  native: FakeAnthropic | FakeOpenAI;
  gateway: GatewayProcess;
  modelID: string;
  keys: () => string[];
  stop: () => Promise<void>;
};

async function startBYOKAttemptGateway(name: "anthropic" | "openai"): Promise<BYOKAttemptGateway> {
  if (name === "anthropic") {
    const [native, gateway] = await startCloudGateway();
    return { native, gateway, modelID: BYOK_MODEL, keys: () => native.requests.map((request) => request.apiKey ?? ""), stop: () => settleCleanup(() => gateway.stop(), () => native.stop()) };
  }
  const configured = await FakeAnthropic.start();
  const native = await FakeOpenAI.start(false);
  native.backendModel = "request-only-native";
  const proxy = await startNativeProviderProxy({ "api.openai.com:443": native.url });
  let gateway: GatewayProcess | undefined;
  try {
    gateway = await GatewayProcess.start(nativeProxyBinaryPath, configured.url, [], nativeProxyEnvironment(proxy.url), "cloud-gateway");
    gateway.nativeProxy = proxy;
  } catch (error) {
    await settleCleanup(() => proxy.stop(), () => native.stop(), () => configured.stop());
    throw error;
  }
  const started = gateway;
  return {
    native, gateway: started, modelID: `openai/${native.backendModel}`,
    keys: () => native.requests.map((request) => (request.apiKey ?? "").replace(/^Bearer /, "")),
    stop: () => settleCleanup(() => started.stop(), () => native.stop(), () => configured.stop()),
  };
}

function byokOptions(name: "anthropic" | "openai", keys: readonly string[], text = "normal-stream"): LanguageModelV4CallOptions {
  const unused = name === "anthropic" ? "openai" : "anthropic";
  return {
    ...cloudCall(text),
    providerOptions: { gateway: { byok: { [name]: keys.map((apiKey) => ({ apiKey })), [unused]: [{ apiKey: "byok-unused-provider-key" }] } } },
  };
}

// byokMetadata returns the provider metadata one client exposes for a BYOK call:
// the error's when status is set, otherwise the unary result's or stream finish's.
async function byokMetadata(gateway: GatewayProcess, language: "go" | "typescript", mode: "generate" | "stream", modelID: string, options: LanguageModelV4CallOptions, status?: number): Promise<any> {
  if (language === "go") {
    const result = await captureGoClient(goClientBinaryPath, { mode, modelID, options, baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN });
    assert.equal(result.error?.statusCode, status);
    if (status !== undefined) return result.error.apiError.data.providerMetadata;
    return mode === "generate" ? result.result.providerMetadata : result.partMetadata.at(-1);
  }
  const model = gateway.client()(modelID);
  if (status !== undefined) {
    let metadata: any;
    await assert.rejects(async () => mode === "generate" ? await model.doGenerate(options) : await model.doStream(options), (error: any) => {
      assert.equal(error.statusCode, status);
      metadata = error.cause.data.providerMetadata;
      return true;
    });
    return metadata;
  }
  if (mode === "generate") return (await model.doGenerate(options)).providerMetadata;
  const parts = await collectGatewayStream((await model.doStream(options)).stream);
  assert.equal(parts.at(-1)?.type, "finish");
  return (parts.at(-1) as any).providerMetadata;
}

class RecordingProxy {
  readonly received: Array<{ path: string; headers: IncomingMessage["headers"]; body: string }> = [];

  private constructor(private readonly server: ReturnType<typeof createServer>, readonly url: string) {}

  static async start(target: string): Promise<RecordingProxy> {
    let proxy: RecordingProxy;
    const server = createServer((request, response) => {
      const captured = { path: request.url ?? "/", headers: { ...request.headers }, body: "" };
      proxy.received.push(captured);
      const upstream = httpRequest(target + captured.path, { method: request.method, headers: request.headers, signal: AbortSignal.timeout(15_000) }, (reply) => {
        response.writeHead(reply.statusCode!, reply.headers);
        response.flushHeaders();
        reply.pipe(response);
      });
      upstream.on("error", () => response.destroy());
      request.on("data", (chunk: Buffer) => { captured.body += chunk.toString(); upstream.write(chunk); });
      request.on("end", () => upstream.end());
    });
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("recording proxy did not bind TCP");
    proxy = new RecordingProxy(server, `http://127.0.0.1:${address.port}`);
    return proxy;
  }

  baseURL(gateway: GatewayProcess): string {
    return this.url + gateway.baseURL.slice(gateway.url.length);
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }
}

async function startGateway(extraArgs: string[] = [], extraEnv: Record<string, string> = {}, backendModel = "backend-private"): Promise<[FakeAnthropic, GatewayProcess]> {
  const fake = await FakeAnthropic.start();
  fake.backendModel = backendModel;
  try {
    return [fake, await GatewayProcess.start(binaryPath, fake.url, extraArgs, extraEnv, "access-token", undefined, undefined, backendModel)];
  } catch (error) {
    await settleCleanup(() => fake.stop());
    throw error;
  }
}

async function startCompatibleGateway(extraArgs: string[] = [], extraEnv: Record<string, string> = {}): Promise<[FakeCompatible, GatewayProcess]> {
  const fake = await FakeCompatible.start();
  try {
    return [fake, await GatewayProcess.start(binaryPath, "", extraArgs, extraEnv, "access-token", compatibleConfig(fake.url))];
  } catch (error) {
    await settleCleanup(() => fake.stop());
    throw error;
  }
}

async function startOpenAIGateway(): Promise<[FakeOpenAI, GatewayProcess]> {
  const fake = await FakeOpenAI.start();
  try {
    return [fake, await GatewayProcess.start(binaryPath, "", [], {}, "access-token", openAIConfig(fake.url))];
  } catch (error) {
    await settleCleanup(() => fake.stop());
    throw error;
  }
}

function compatibleConfig(url: string): string {
  return `providers:\n  compatible-primary:\n    type: openai-compatible\n    apiKeyEnv: GATEWAY_TEST_COMPATIBLE_KEY\n    baseURL: ${url}/v1\n    providerName: compatible-backend\nmodels:\n  grafana/compatible:\n    name: Grafana Compatible\n    description: Integration model\n    primary:\n      provider: compatible-primary\n      model: backend-private\n    aliases:\n      - compatible\n`;
}

function openAIConfig(url: string, fallbackURL?: string): string {
  const secondary = fallbackURL ? `  openai-secondary:\n    type: openai\n    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY\n    baseURL: ${fallbackURL}/v1\n` : "";
  const fallback = fallbackURL ? `    fallback:\n      - provider: openai-secondary\n        model: backend-private\n` : "";
  return `providers:\n  openai-primary:\n    type: openai\n    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY\n    baseURL: ${url}/v1\n${secondary}models:\n  grafana/openai:\n    name: Grafana OpenAI\n    description: Integration model\n    primary:\n      provider: openai-primary\n      model: backend-private\n${fallback}    aliases:\n      - openai\n`;
}

function anthropicConfig(url: string, backendModel = "backend-private"): string {
  return `providers:\n  anthropic-primary:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${url}\nmodels:\n  grafana/assistant:\n    name: Grafana Assistant\n    description: Integration model\n    primary:\n      provider: anthropic-primary\n      model: ${backendModel}\n    aliases:\n      - assistant\n`;
}

function anthropicFallbackConfig(primaryURL: string, fallbackURL: string, backendModel = "backend-private"): string {
  return `providers:\n  anthropic-primary:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${primaryURL}\n  anthropic-secondary:\n    type: anthropic\n    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY\n    baseURL: ${fallbackURL}\nmodels:\n  grafana/assistant:\n    name: Grafana Assistant\n    description: Integration model\n    primary:\n      provider: anthropic-primary\n      model: ${backendModel}\n    fallback:\n      - provider: anthropic-secondary\n        model: ${backendModel}\n    aliases:\n      - assistant\n`;
}

function withoutConfiguredExecution(value: unknown): unknown {
  if (typeof value === "string" && /^[\[{]/.test(value)) {
    let parsed: unknown;
    try { parsed = JSON.parse(value); } catch { return value; }
    return withoutConfiguredExecution(parsed);
  }
  if (Array.isArray(value)) return value.map(withoutConfiguredExecution);
  if (value == null || typeof value !== "object") return value;
  const result = Object.fromEntries(Object.entries(value).map(([key, item]) => [key, withoutConfiguredExecution(item)]));
  const metadata = (result.gateway ? result : result.providerMetadata) as Record<string, any> | undefined;
  if (metadata?.gateway?.execution) {
    const execution = metadata.gateway.execution;
    assert.deepEqual(Object.keys(execution).sort(), ["attempts", "canonicalModelId", "requestedModelId"]);
    for (const attempt of execution.attempts) {
      assert.ok(Object.keys(attempt).every(key => ["providerInstance", "provider", "modelId", "outcome", "error"].includes(key)));
      if (attempt.error) assert.ok(Object.keys(attempt.error).every(key => ["message", "type", "code", "statusCode"].includes(key)));
    }
    delete metadata.gateway.execution;
    if (Object.keys(metadata.gateway).length === 0) delete metadata.gateway;
    if (Object.keys(metadata).length === 0) delete result.providerMetadata;
  }
  if ((value as any).providerMetadata?.gateway?.execution && result.providerMetadata && Object.keys(result.providerMetadata as object).length === 0) {
    delete result.providerMetadata;
  }
  return result;
}

function assertPrivateValuesAbsent(value: unknown, fake: FakeAnthropic, extra: string[] = [], nativeResponse = false): void {
  const serialized = JSON.stringify(value);
  for (const secret of [TEST_TOKEN, "integration-anthropic-key", "GATEWAY_TEST_ANTHROPIC_KEY", "anthropic-primary", ...(nativeResponse ? [] : ["backend-private"]), "provider-secret-response", fake.url, ...extra]) {
    assert.ok(!serialized.includes(secret), `private test marker escaped into a client/service surface: ${secret}`);
  }
}

function assertConsumerSecretsAbsent(value: unknown, extra: string[] = []): void {
  const serialized = JSON.stringify(value);
  for (const credential of [TEST_TOKEN, "integration-anthropic-key", "integration-compatible-key", "integration-openai-key", "GATEWAY_TEST_ANTHROPIC_KEY", ...extra]) assert.ok(!serialized.includes(credential), `actual credential escaped into consumer output: ${credential}`);
}

function assertDiscoverySecretsAbsent(value: unknown, fake: FakeAnthropic, extra: string[] = []): void {
  const serialized = JSON.stringify(value);
  for (const secret of [TEST_TOKEN, "integration-anthropic-key", "GATEWAY_TEST_ANTHROPIC_KEY", "provider-secret-response", fake.url, ...extra]) {
    assert.ok(!serialized.includes(secret), "credential or unrelated configuration escaped into discovery");
  }
}

async function settleCleanup(...actions: Array<() => Promise<void>>): Promise<void> {
  const results = await Promise.allSettled(actions.map((action) => action()));
  const failures = results.flatMap((result) => result.status === "rejected" ? [result.reason] : []);
  if (failures.length > 0) throw new AggregateError(failures, "Gateway integration cleanup failed");
}

async function withTimeout<T>(promise: Promise<T>, timeoutMs: number, message: string): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  try {
    const timeout = new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new Error(message)), timeoutMs);
      timer.unref();
    });
    return await Promise.race([promise, timeout]);
  } finally {
    if (timer != null) clearTimeout(timer);
  }
}

type Topology = "cloud" | "self-hosted";
type CredentialRequest = { kind: "service" | "id-token" | "relay" | "delegated" | "session" | "access-policy"; service?: string; identityType?: string; uid?: string; subject?: string; namespace?: string };

function flagEnvironment(args: string[]): Record<string, string> {
  const environment: Record<string, string> = {};
  for (const arg of args) {
    const match = /^--(no-)?([a-z0-9.-]+)(?:=(.*))?$/.exec(arg);
    if (match == null) throw new Error(`unsupported Gateway flag: ${arg}`);
    const name = `GF_PLUGIN_${match[2]!.toUpperCase().replace(/[.-]/g, "_")}`;
    environment[name] = match[3] ?? (match[1] ? "false" : "true");
  }
  return environment;
}

async function firstLine(stream: NodeJS.ReadableStream, exited: Promise<unknown>, timeoutMs: number): Promise<string | undefined> {
  let buffered = "";
  const line = new Promise<string>((resolve) => {
    stream.on("data", (chunk: Buffer) => {
      buffered += chunk.toString();
      const end = buffered.indexOf("\n");
      if (end >= 0) resolve(buffered.slice(0, end));
    });
  });
  return withTimeout(Promise.race([line, exited.then(() => undefined)]), timeoutMs, "timed out waiting for the plugin host");
}

type ProcessExit = { code: number | null; signal: NodeJS.Signals | null };

class GatewayProcess {
  static lastFailedDirectory: string | undefined;

  readonly process: ChildProcess;
  readonly url: string;
  readonly baseURL: string;
  readonly apiRoot: string;
  readonly directory: string;
  nativeProxy?: Awaited<ReturnType<typeof startNativeProviderProxy>>;
  private stopped = false;
  private readonly exited: Promise<ProcessExit>;
  private readonly output: { stderr: string };

  private constructor(proc: ChildProcess, directory: string, exited: Promise<ProcessExit>, output: { stderr: string }, url: string, routePrefix: string) {
    this.process = proc;
    this.directory = directory;
    this.exited = exited;
    this.output = output;
    this.url = url;
    this.baseURL = `${url}${routePrefix}`;
    this.apiRoot = `${url}${routePrefix.slice(0, routePrefix.indexOf("/namespaces/"))}`;
  }

  get stderr(): string {
    return this.output.stderr;
  }

  static async start(binary: string, anthropicURL: string, extraArgs: string[] = [], extraEnv: Record<string, string> = {}, mode: "access-token" | "cloud-gateway" = "access-token", configYAML?: string, fallbackURL?: string, backendModel = "backend-private", namespace = TEST_NAMESPACE, { isolateAWS = false, hostArgs = [] }: { isolateAWS?: boolean; hostArgs?: readonly string[] } = {}): Promise<GatewayProcess> {
    const directory = mkdtempSync(join(tmpdir(), "grafana-ai-gateway-process-"));
    this.lastFailedDirectory = undefined;
    const topology: Topology = mode === "cloud-gateway" ? "cloud" : "self-hosted";
    let proc: ChildProcess | undefined;
    let exited: Promise<ProcessExit> | undefined;
    const output = { stderr: "" };
    try {
      const modelCatalog = fallbackURL
        ? anthropicFallbackConfig(anthropicURL, fallbackURL, backendModel)
        : configYAML ?? anthropicConfig(anthropicURL, backendModel);
      const endpoints = `${modelCatalog}\n${extraEnv.GF_PLUGIN_CUSTOM_ENDPOINTS ?? ""}`;
      const usesTLSFixture = (endpoints.match(/https:\/\/127\.0\.0\.1:\d+/g) ?? []).some(url => tlsFixtureOrigins.has(url));
      const testTrust = usesTLSFixture
        ? { GATEWAY_TEST_CA_FILE: loopbackCertificate, GODEBUG: [nodeProcess.env.GODEBUG, "x509usefallbackroots=1"].filter(Boolean).join(",") }
        : {};
      proc = spawn(hostBinaryPath, ["--plugin", usesTLSFixture ? nativeProxyBinaryPath : binary, "--topology", topology, "--namespace", namespace, "--service-account-token", TEST_TOKEN, "--log-level", "debug", "--route-deadline", ROUTE_DEADLINE, "--manifest", MANIFEST_PATH, ...hostArgs], {
        cwd: directory,
        stdio: ["ignore", "pipe", "pipe"],
        env: {
          ...Object.fromEntries(Object.entries(nodeProcess.env).filter(([name]) => !name.startsWith("AGENTO11Y_") && !name.startsWith("SIGIL_") && !name.startsWith("GRAFANA_JWKS") && !name.startsWith("GF_") && !(isolateAWS && name.startsWith("AWS_")))),
          ...(isolateAWS ? { AWS_CONFIG_FILE: join(directory, "aws-config"), AWS_SHARED_CREDENTIALS_FILE: join(directory, "aws-credentials") } : {}),
          GF_PLUGIN_MODEL_CATALOG: modelCatalog,
          GF_PLUGIN_ACCESS_MODE: topology,
          ...(topology === "cloud" ? { GF_PLUGIN_ACCESS_INTERNAL_SERVICES: INTERNAL_SERVICE } : {}),
          GATEWAY_TEST_ANTHROPIC_KEY: "integration-anthropic-key",
          GATEWAY_TEST_COMPATIBLE_KEY: "integration-compatible-key",
          GATEWAY_TEST_OPENAI_KEY: "integration-openai-key",
          ...flagEnvironment(extraArgs),
          ...testTrust,
          ...extraEnv,
        },
      });
      proc.stderr?.on("data", (chunk: Buffer) => { output.stderr += chunk.toString(); });
      exited = new Promise<ProcessExit>((resolve, reject) => {
        proc!.once("error", reject);
        proc!.once("close", (code, signal) => resolve({ code, signal }));
      });
      const line = await firstLine(proc.stdout!, exited, READY_TIMEOUT_MS);
      if (line == null) {
        const exit = await exited;
        throw new Error(`gateway exited unsuccessfully: code=${exit.code} signal=${exit.signal}\n${output.stderr}`);
      }
      const ready = JSON.parse(line) as { url: string; routePrefix: string };
      const gateway = new GatewayProcess(proc, directory, exited, output, ready.url, ready.routePrefix);
      if (!await gateway.ready()) throw new Error(`gateway plugin is not healthy\n${gateway.stderr}`);
      return gateway;
    } catch (error) {
      this.lastFailedDirectory = directory;
      try {
        if (proc != null && exited != null && proc.exitCode == null && proc.signalCode == null) {
          proc.kill("SIGTERM");
          await withTimeout(exited, 5_000, "gateway did not exit").catch(() => proc!.kill("SIGKILL"));
        }
      } finally {
        rmSync(directory, { recursive: true, force: true });
      }
      throw error;
    }
  }

  client(token = TEST_TOKEN) {
    return createGateway({ apiKey: token, baseURL: this.baseURL });
  }

  accessTokenClient(token: string) {
    return createGateway({
      apiKey: "x-access-token-only",
      baseURL: this.baseURL,
      fetch: (input, init) => {
        const headers = new Headers(init?.headers);
        headers.delete("authorization");
        headers.set("x-access-token", token);
        return fetch(input, { ...init, headers });
      },
    });
  }

  async credential(request: CredentialRequest): Promise<string> {
    const response = await fetch(`${this.url}/platformhost/credentials`, { method: "POST", body: JSON.stringify(request), signal: AbortSignal.timeout(2_000) });
    assert.equal(response.status, 200, await response.clone().text());
    return (await response.json()).token;
  }

  async metrics(): Promise<string> {
    const response = await fetch(`${this.url}/platformhost/metrics`, { signal: AbortSignal.timeout(2_000) });
    assert.equal(response.status, 200);
    return response.text();
  }

  async ready(): Promise<boolean> {
    try {
      const response = await fetch(`${this.url}/platformhost/health`, { signal: AbortSignal.timeout(2_000) });
      return response.ok && (await response.json()).status === "OK";
    } catch {
      return false;
    }
  }

  async stop(): Promise<void> {
    try {
      if (!this.stopped) {
        this.stopped = true;
        try {
          await fetch(`${this.url}/platformhost/stop`, { method: "POST", signal: AbortSignal.timeout(5_000) });
        } catch {
          this.process.kill("SIGTERM");
        }
      }
      let exit: ProcessExit;
      try {
        exit = await withTimeout(this.exited, 5_000, `gateway did not exit: ${this.stderr}`);
      } catch (error) {
        if (this.process.exitCode == null && this.process.signalCode == null) this.process.kill("SIGKILL");
        await withTimeout(this.exited, 5_000, `gateway did not exit after SIGKILL: ${this.stderr}`);
        throw error;
      }
      if (exit.code !== 0 || exit.signal != null) {
        throw new Error(`gateway exited unsuccessfully: code=${exit.code} signal=${exit.signal}\n${this.stderr}`);
      }
    } finally {
      const proxy = this.nativeProxy;
      this.nativeProxy = undefined;
      await proxy?.stop();
      rmSync(this.directory, { recursive: true, force: true });
    }
  }
}

type FakeRequest = { path: string; apiKey?: string; headers: IncomingMessage["headers"]; body: Record<string, unknown> };

const largeText = "x".repeat(9 << 20);
const largeDelta = "d".repeat(1536 << 10);
const largeUsagePadding = "u".repeat(1536 << 10);

const longDelta = "l".repeat(1 << 20);
const longDeltaCount = 20;

function writeLongAnthropicStream(response: ServerResponse): void {
  response.writeHead(200, { "Content-Type": "text/event-stream" });
  const event = (value: { type: string; [key: string]: unknown }) => response.write(`event: ${value.type}\ndata: ${JSON.stringify(value)}\n\n`);
  event({ type: "message_start", message: { id: "msg_long", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } });
  event({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } });
  for (let i = 0; i < longDeltaCount; i++) event({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: longDelta } });
  event({ type: "content_block_stop", index: 0 });
  event({ type: "message_delta", delta: { stop_reason: "end_turn", stop_sequence: null }, usage: { output_tokens: 3 } });
  event({ type: "message_stop" });
  response.end();
}

function writeLargeAnthropicOutput(streaming: boolean, response: ServerResponse): void {
  const usage = { input_tokens: 2, output_tokens: 3, native_padding: largeUsagePadding };
  if (!streaming) {
    response.writeHead(200, { "Content-Type": "application/json" });
    response.end(JSON.stringify({ id: "msg_large", type: "message", role: "assistant", model: "backend-private", content: [{ type: "text", text: largeText }], stop_reason: "end_turn", stop_sequence: null, usage }));
    return;
  }
  response.writeHead(200, { "Content-Type": "text/event-stream" });
  const event = (value: { type: string; [key: string]: unknown }) => response.write(`event: ${value.type}\ndata: ${JSON.stringify(value)}\n\n`);
  event({ type: "message_start", message: { id: "msg_large", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } });
  event({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } });
  event({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: largeDelta } });
  event({ type: "content_block_stop", index: 0 });
  event({ type: "message_delta", delta: { stop_reason: "end_turn", stop_sequence: null }, usage });
  event({ type: "message_stop" });
  response.end();
}

class FakeAnthropic {
  metadata = false;
  readonly url: string;
  readonly requests: FakeRequest[] = [];
  readonly violations: string[] = [];
  readonly canceled = new Set<string>();
  holdModelListing = false;
  normalStreamGate?: Promise<void>;
  redirectTo?: string;
  failureStatus?: number;
  streamErrorMessage?: string;
  failureCode?: string | number;
  accountKeys: string[] = [];
  keyFailures = new Map<string, number>();
  functionTools = false;
  providerTools = false;
  providerToolCaller = false;
  backendModel = "backend-private";
  apiKey = "integration-anthropic-key";
  private readonly server: ReturnType<typeof createServer>;

  private constructor(server: ReturnType<typeof createServer>, url: string) {
    this.server = server;
    this.url = url;
  }

  static async start(tls = false): Promise<FakeAnthropic> {
    let fake: FakeAnthropic;
    const server = fixtureServer(tls, (request, response) => void fake.handle(request, response));
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("fake server did not bind TCP");
    fake = new FakeAnthropic(server, fixtureURL(tls, address.port));
    return fake;
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }

  async waitForCancellation(marker: string): Promise<void> {
    await poll(async () => this.canceled.has(marker), 5_000, `Anthropic cancellation for ${marker}`);
  }

  private async handle(request: IncomingMessage, response: ServerResponse): Promise<void> {
    if (this.holdModelListing && request.method === "GET" && request.url?.split("?", 1)[0] === "/v1/models") {
      response.once("close", () => this.canceled.add("model-listing"));
      return;
    }
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    const body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>;
    const serialized = JSON.stringify(body);
    const marker = ["silent-abort", "silent-shutdown", "silent-unary-shutdown", "normal-stream", "provider-error", "redirect", "oversized"]
      .find((value) => serialized.includes(value));
    const apiKey = singleHeader(request.headers["x-api-key"]) ?? "";
    this.requests.push({ path: request.url ?? "", apiKey, headers: { ...request.headers }, body });
    if (request.url !== "/v1/messages") this.violations.push(`path=${request.url}`);
    if (apiKey !== this.apiKey && !this.accountKeys.includes(apiKey)) this.violations.push("api-key");
    if (body.model !== this.backendModel) this.violations.push(`model=${String(body.model)}`);
    if (request.headers["x-access-token"] != null || request.headers["x-grafana-id"] != null) this.violations.push("forwarded-caller-credential");

    if (serialized.includes("wp17-reasoning")) {
      response.writeHead(200,{"Content-Type":"text/event-stream"});
      const events=[
        {type:"message_start",message:{id:"r",type:"message",role:"assistant",model:"backend-private",content:[],stop_reason:null,usage:{input_tokens:2,output_tokens:0}}},
        {type:"content_block_start",index:0,content_block:{type:"thinking",thinking:"",signature:""}},
        {type:"content_block_delta",index:0,delta:{type:"thinking_delta",thinking:"private thought"}},
        {type:"content_block_delta",index:0,delta:{type:"signature_delta",signature:"end-signature"}},
        {type:"content_block_stop",index:0},
        {type:"message_delta",delta:{stop_reason:"end_turn",stop_sequence:null},usage:{output_tokens:3}},
        {type:"message_stop"},
      ];
      for(const event of events)response.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
      response.end();return;
    }

    const keyFailure = this.keyFailures.get(apiKey);
    if (keyFailure != null) {
      response.writeHead(keyFailure, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ type: "error", error: { type: accountFailureType(keyFailure), message: `account failure ${apiKey}` } }));
      return;
    }
    if (this.failureStatus != null) {
      response.writeHead(this.failureStatus, { "Content-Type": "application/json", "x-private-provider": "backend-private" });
      response.end(JSON.stringify({ type: "error", error: { type: "api_error", code: this.failureCode, message: serialized.includes("configured-key-summary") ? "integration-anthropic-key integration-openai-key integration-agento11y-key own-byok-key" : `provider-secret-response ${this.apiKey} backend-private` }, request_id: "backend-private-request" }));
      return;
    }
    if (this.metadata) { nativeMetadataReply("anthropic", body, response); return; }
    if (serialized.includes("wp112-fallback-marker")) {
      const fallbackBlock = { type: "fallback", from: { model: "claude-a" }, to: { model: "claude-b" } };
      if (body.stream !== true) {
        response.writeHead(200, { "Content-Type": "application/json" });
        response.end(JSON.stringify({ id: "msg_fallback", type: "message", role: "assistant", model: "backend-private", content: [fallbackBlock, { type: "text", text: "fallback answer" }], stop_reason: "end_turn", stop_sequence: null, usage: { input_tokens: 2, output_tokens: 3 } }));
        return;
      }
      response.writeHead(200, { "Content-Type": "text/event-stream" });
      const events: Array<{ type: string; [key: string]: unknown }> = [
        { type: "message_start", message: { id: "msg_fallback", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } },
        { type: "content_block_start", index: 0, content_block: fallbackBlock },
        { type: "content_block_stop", index: 0 },
        { type: "content_block_start", index: 1, content_block: { type: "text", text: "" } },
        { type: "content_block_delta", index: 1, delta: { type: "text_delta", text: "fallback answer" } },
        { type: "content_block_stop", index: 1 },
        { type: "message_delta", delta: { stop_reason: "end_turn", stop_sequence: null }, usage: { output_tokens: 3 } },
        { type: "message_stop" },
      ];
      for (const event of events) response.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
      response.end();
      return;
    }
    if (marker === "silent-unary-shutdown") {
      response.once("close", () => this.canceled.add(marker));
      return;
    }
    if (serialized.includes("long-output") && body.stream === true) {
      writeLongAnthropicStream(response);
      return;
    }
    if (serialized.includes("large-output")) {
      writeLargeAnthropicOutput(body.stream === true, response);
      return;
    }

    if (this.redirectTo != null) {
      response.writeHead(307, { Location: this.redirectTo });
      response.end();
      return;
    }
    if (marker === "provider-error") {
      response.writeHead(502, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ error: { type: "api_error", message: "provider-secret-response" } }));
      return;
    }
    if (this.providerTools || this.providerToolCaller) {
      const messages = body.messages as Array<{ content: Array<{ type: string }> }>;
      const continued = messages.some(message => message.content.some(part => part.type === "server_tool_use" || part.type === "tool_result"));
      const blocks = continued
        ? [{ type: "text", text: "Hosted tools finished." }]
        : this.providerToolCaller
          ? [{ type: "tool_use", id: "call-child", name: "execute", input: {}, caller: { type: "code_execution_20260120", tool_id: "call-parent" } }]
          : [
              { type: "server_tool_use", id: "call-code", name: "code_execution", input: { code: "1+1" }, caller: { type: "direct" } },
              { type: "code_execution_tool_result", tool_use_id: "call-code", content: { type: "code_execution_result", stdout: "2", stderr: "", return_code: 0 } },
              ...(body.mcp_servers ? [
                { type: "mcp_tool_use", id: "call-mcp", name: "echo", server_name: "echo", input: { message: "hello" } },
                { type: "mcp_tool_result", tool_use_id: "call-mcp", is_error: false, content: "done" },
              ] : []),
            ];
      const stopReason = !continued && this.providerToolCaller ? "tool_use" : "end_turn";
      if (body.stream !== true) {
        response.writeHead(200, { "Content-Type": "application/json" });
        response.end(JSON.stringify({ id: "msg_provider_tools", type: "message", role: "assistant", model: "backend-private", content: blocks, stop_reason: stopReason, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 4 } }));
        return;
      }
      response.writeHead(200, { "Content-Type": "text/event-stream" });
      const event = (value: { type: string; [key: string]: unknown }) => response.write(`event: ${value.type}\ndata: ${JSON.stringify(value)}\n\n`);
      event({ type: "message_start", message: { id: "msg_provider_tools", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } });
      for (const [index, block] of blocks.entries()) {
        event({ type: "content_block_start", index, content_block: continued ? { type: "text", text: "" } : block });
        if (continued) event({ type: "content_block_delta", index, delta: { type: "text_delta", text: "Hosted tools finished." } });
        event({ type: "content_block_stop", index });
      }
      event({ type: "message_delta", delta: { stop_reason: stopReason, stop_sequence: null }, usage: { output_tokens: 4 } });
      event({ type: "message_stop" });
      response.end();
      return;
    }
    if (this.functionTools) {
      const messages = body.messages as Array<{ content: Array<{ type: string }> }>;
      const continued = messages.some(message => message.content.some(part => part.type === "tool_result"));
      if (body.stream !== true) {
        response.writeHead(200, { "Content-Type": "application/json" });
        response.end(JSON.stringify({ id: "msg_tools", type: "message", role: "assistant", model: "backend-private", content: continued ? [{ type: "text", text: "It is sunny." }] : [{ type: "tool_use", id: "call-weather", name: "weather", input: { city: "Rio" } }], stop_reason: continued ? "end_turn" : "tool_use", stop_sequence: null, usage: { input_tokens: 2, output_tokens: 3 } }));
        return;
      }
      response.writeHead(200, { "Content-Type": "text/event-stream" });
      const event = (value: { type: string; [key: string]: unknown }) => response.write(`event: ${value.type}\ndata: ${JSON.stringify(value)}\n\n`);
      event({ type: "message_start", message: { id: "msg_tools", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } });
      if (continued) {
        event({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } });
        event({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "It is sunny." } });
      } else {
        event({ type: "content_block_start", index: 0, content_block: { type: "tool_use", id: "call-weather", name: "weather", input: {} } });
        for (const partial_json of ["", '{"city":', '"Rio"}']) event({ type: "content_block_delta", index: 0, delta: { type: "input_json_delta", partial_json } });
      }
      event({ type: "content_block_stop", index: 0 });
      event({ type: "message_delta", delta: { stop_reason: continued ? "end_turn" : "tool_use", stop_sequence: null }, usage: { output_tokens: 3 } });
      event({ type: "message_stop" });
      response.end();
      return;
    }
    if (body.stream !== true) {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify({
        id: "msg_test", type: "message", role: "assistant", model: "backend-private",
        content: [{ type: "text", text: "hello from fake Anthropic" }],
        stop_reason: "end_turn", stop_sequence: null,
        usage: { input_tokens: 2, output_tokens: 3 },
      }));
      return;
    }

    response.writeHead(200, { "Content-Type": "text/event-stream" });
    response.write(`event: message_start\ndata: ${JSON.stringify({ type: "message_start", message: { id: "msg_test", type: "message", role: "assistant", model: "backend-private", content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 2, output_tokens: 0 } } })}\n\n`);
    if (this.streamErrorMessage) {
      response.write(`event: content_block_start\ndata: ${JSON.stringify({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } })}\n\n`);
      response.write(`event: content_block_delta\ndata: ${JSON.stringify({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: this.streamErrorMessage } })}\n\n`);
      response.write(`event: content_block_stop\ndata: ${JSON.stringify({ type: "content_block_stop", index: 0 })}\n\n`);
      response.write(`event: error\ndata: ${JSON.stringify({ type: "error", error: { type: "api_error", message: this.streamErrorMessage } })}\n\n`);
      response.end();
      return;
    }
    if (marker === "normal-stream") {
      if (this.normalStreamGate) await this.normalStreamGate;
      response.write(`event: content_block_start\ndata: ${JSON.stringify({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } })}\n\n`);
      response.write(`event: content_block_delta\ndata: ${JSON.stringify({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text: "hello from fake Anthropic stream" } })}\n\n`);
      response.write(`event: content_block_stop\ndata: ${JSON.stringify({ type: "content_block_stop", index: 0 })}\n\n`);
      response.write(`event: message_delta\ndata: ${JSON.stringify({ type: "message_delta", delta: { stop_reason: "end_turn", stop_sequence: null }, usage: { input_tokens: 2, output_tokens: 6 } })}\n\n`);
      response.end(`event: message_stop\ndata: {"type":"message_stop"}\n\n`);
      return;
    }
    request.once("close", () => { if (marker != null) this.canceled.add(marker); });
    response.once("close", () => { if (marker != null) this.canceled.add(marker); });
  }
}

class FakeCompatible {
  releaseStream?: Promise<void>;
  messages = false;
  metadata = false;
  structuredOutput = false;
  readonly url: string;
  readonly requests: FakeRequest[] = [];
  readonly violations: string[] = [];
  readonly canceled = new Set<string>();
  redirectTo?: string;
  failWithSecret = false;
  private readonly server: ReturnType<typeof createServer>;

  private constructor(server: ReturnType<typeof createServer>, url: string) {
    this.server = server;
    this.url = url;
  }

  static async start(): Promise<FakeCompatible> {
    let fake: FakeCompatible;
    const server = createServer((request, response) => void fake.handle(request, response));
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("fake server did not bind TCP");
    fake = new FakeCompatible(server, `http://127.0.0.1:${address.port}`);
    return fake;
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }

  async waitForCancellation(marker: string): Promise<void> {
    await poll(async () => this.canceled.has(marker), 5_000, `compatible cancellation for ${marker}`);
  }

  private async handle(request: IncomingMessage, response: ServerResponse): Promise<void> {
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    const body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>;
    const marker = ["silent-abort", "normal-stream"].find((value) => JSON.stringify(body).includes(value));
    const authorization = singleHeader(request.headers.authorization);
    this.requests.push({ path: request.url ?? "", apiKey: authorization, headers: { ...request.headers }, body });
    if (request.url !== "/v1/chat/completions") this.violations.push(`path=${request.url}`);
    if (authorization !== "Bearer integration-compatible-key") this.violations.push("authorization");
    if (body.model !== "backend-private") this.violations.push(`model=${String(body.model)}`);

    if (JSON.stringify(body).includes("wp17-reasoning")) {
      if (body.stream !== true) {
        response.writeHead(200,{"Content-Type":"application/json"});
        response.end(JSON.stringify({id:"reasoning",object:"chat.completion",created:1,model:"backend-private",choices:[{index:0,message:{role:"assistant",content:null,reasoning_content:"private thought"},finish_reason:"stop"}],usage:{prompt_tokens:2,completion_tokens:3,total_tokens:5,completion_tokens_details:{reasoning_tokens:3}}}));
      } else {
        response.writeHead(200,{"Content-Type":"text/event-stream"});
        for(const choices of [[{index:0,delta:{role:"assistant",reasoning_content:"private thought"},finish_reason:null}],[{index:0,delta:{},finish_reason:"stop"}]]) response.write(`data: ${JSON.stringify({id:"reasoning",object:"chat.completion.chunk",created:1,model:"backend-private",choices})}\n\n`);
        response.end("data: [DONE]\n\n");
      }
      return;
    }

    if (this.redirectTo != null) {
      response.writeHead(307, { Location: this.redirectTo });
      response.end();
      return;
    }
    if (this.failWithSecret) {
      response.writeHead(502, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ error: { type: "server_error", message: "provider-secret-response" } }));
      return;
    }
    if (this.messages) { messagesReply(body, response); return; }
    if (this.metadata) { nativeMetadataReply("compatible", body, response); return; }
    if (body.stream !== true) {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify({
        id: "chatcmpl-test", object: "chat.completion", created: 1, model: "backend-private",
        choices: [{ index: 0, message: { role: "assistant", content: this.structuredOutput ? '{"value":"ok"}' : "hello from fake compatible" }, finish_reason: "stop" }],
        usage: { prompt_tokens: 2, completion_tokens: 3, total_tokens: 5 },
      }));
      return;
    }

    response.writeHead(200, { "Content-Type": "text/event-stream" });
    response.flushHeaders();
    if (marker === "normal-stream") {
      await this.releaseStream;
      if (response.destroyed) return;
      const chunk = (fields: Record<string, unknown>) => `data: ${JSON.stringify({ id: "chatcmpl-test", object: "chat.completion.chunk", created: 1, model: "backend-private", ...fields })}\n\n`;
      response.write(chunk({ choices: [{ index: 0, delta: { role: "assistant", content: this.structuredOutput ? '{"value":"ok"}' : "hello from fake compatible stream" }, finish_reason: null }] }));
      response.write(chunk({ choices: [{ index: 0, delta: {}, finish_reason: "stop" }] }));
      response.write(chunk({ choices: [], usage: { prompt_tokens: 2, completion_tokens: 6, total_tokens: 8 } }));
      response.end("data: [DONE]\n\n");
      return;
    }
    request.once("close", () => { if (marker != null) this.canceled.add(marker); });
    response.once("close", () => { if (marker != null) this.canceled.add(marker); });
  }
}

function fixtureServer(tls: boolean, handler: (req: IncomingMessage, res: ServerResponse) => void): ReturnType<typeof createServer> {
  return tls ? createTLSServer({ cert: readFileSync(loopbackCertificate), key: readFileSync(loopbackKey) }, handler) : createServer(handler);
}

function fixtureURL(tls: boolean, port: number): string {
  const url = `${tls ? "https" : "http"}://127.0.0.1:${port}`;
  if (tls) tlsFixtureOrigins.add(url);
  return url;
}

class FakeOpenAI {
 approvals = false;
 approvalFailure = false;
  metadata = false;
  structuredOutput = false;
  readonly url: string;
  readonly requests: FakeRequest[] = [];
  readonly violations: string[] = [];
  redirectTo?: string;
  failWithSecret = false;
  failureCode?: string | number;
  sources = false;
  accountKeys: string[] = [];
  keyFailures = new Map<string, number>();
  keyPreflightErrors = new Map<string, string>();
  apiKey = "integration-openai-key";
  backendModel = "backend-private";
  private readonly server: ReturnType<typeof createServer>;

  private constructor(server: ReturnType<typeof createServer>, url: string) {
    this.server = server;
    this.url = url;
  }

  static async start(tls = true): Promise<FakeOpenAI> {
    let fake: FakeOpenAI;
    const server = fixtureServer(tls, (request, response) => void fake.handle(request, response));
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("fake server did not bind TCP");
    fake = new FakeOpenAI(server, fixtureURL(tls, address.port));
    return fake;
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }

  private async handle(request: IncomingMessage, response: ServerResponse): Promise<void> {
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    const body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>;
    const authorization = singleHeader(request.headers.authorization);
    this.requests.push({ path: request.url ?? "", apiKey: authorization, headers: { ...request.headers }, body });
    if (request.url !== "/v1/responses") this.violations.push(`path=${request.url}`);
    const apiKey = authorization?.replace(/^Bearer /, "") ?? "";
    if (authorization !== `Bearer ${this.apiKey}` && !this.accountKeys.some((key) => authorization === `Bearer ${key}`)) this.violations.push("authorization");
    if (body.model !== this.backendModel) this.violations.push(`model=${String(body.model)}`);

    if (JSON.stringify(body).includes("wp17-reasoning")) {
      response.writeHead(200,{"Content-Type":"text/event-stream"});
      const item={type:"reasoning",id:"rs_wp17",summary:[{type:"summary_text",text:"private thought"}],encrypted_content:"final-encrypted"};
      const events=[
        {type:"response.created",response:{id:"resp_wp17",object:"response",created_at:1,status:"in_progress",model:"backend-private",output:[],usage:null}},
        {type:"response.output_item.added",output_index:0,item:{...item,summary:[],encrypted_content:null}},
        {type:"response.reasoning_summary_text.delta",output_index:0,item_id:"rs_wp17",summary_index:0,delta:"private thought"},
        {type:"response.output_item.done",output_index:0,item},
        {type:"response.completed",response:{id:"resp_wp17",object:"response",created_at:1,status:"completed",model:"backend-private",output:[item],usage:{input_tokens:2,output_tokens:3,output_tokens_details:{reasoning_tokens:3},total_tokens:5}}},
      ];
      events.forEach((event,index)=>response.write(`event: ${event.type}\ndata: ${JSON.stringify({...event,sequence_number:index})}\n\n`));
      response.end();return;
    }

    const preflightError = this.keyPreflightErrors.get(apiKey);
    if (body.stream === true && preflightError != null) {
      const started = { id: "resp_preflight", object: "response", created_at: 1, status: "in_progress", model: this.backendModel, output: [], usage: null };
      response.writeHead(200, { "Content-Type": "text/event-stream" });
      for (const [index, event] of [
        { type: "response.created", response: started },
        { type: "response.in_progress", response: started },
        { type: "error", code: preflightError, message: `preflight failure ${apiKey}`, param: null },
      ].entries()) response.write(`event: ${event.type}\ndata: ${JSON.stringify({ ...event, sequence_number: index })}\n\n`);
      response.end();
      return;
    }
    const keyFailure = this.keyFailures.get(apiKey);
    if (keyFailure != null) {
      response.writeHead(keyFailure, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ error: { type: accountFailureType(keyFailure), message: `account failure ${apiKey}` } }));
      return;
    }
    if (this.redirectTo != null) {
      response.writeHead(307, { Location: this.redirectTo });
      response.end();
      return;
    }
    if (this.failWithSecret) {
      response.writeHead(502, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ error: { type: "server_error", code: this.failureCode, message: "provider-secret-response" } }));
      return;
    }
    if (this.approvals) { nativeApprovalReply(body, response, this.approvalFailure); return; }
    if (this.metadata) { nativeMetadataReply("openai", body, response); return; }
    const stream = body.stream === true;
    const compaction = JSON.stringify(body).includes("wp112-compaction");
    const text = this.structuredOutput ? '{"value":"ok"}' : stream ? "hello from fake openai stream" : "hello from fake openai";
    const annotations=this.sources ? [
      {type:"url_citation",url:"https://public.example",title:"Public citation",start_index:0,end_index:5},
      {type:"file_path",file_id:"native-file-sk-application",index:0},
    ] : [];
    const message = { id: "msg_test", type: "message", status: "completed", role: "assistant", content: [{ type: "output_text", annotations, logprobs: [], text }] };
    const compactionItem = { type: "compaction", id: "cmp_1", encrypted_content: "ENC" };
    const outputItems = compaction ? [compactionItem, message] : [message];
    const completed = (outputTokens: number) => ({
      id: "resp_test", object: "response", created_at: 1, status: "completed", model: "backend-private", output: outputItems,
      usage: { input_tokens: 2, input_tokens_details: { cached_tokens: 0 }, output_tokens: outputTokens, output_tokens_details: { reasoning_tokens: 0 }, total_tokens: 2 + outputTokens },
    });
    if (!stream) {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end(JSON.stringify(completed(3)));
      return;
    }
    response.writeHead(200, { "Content-Type": "text/event-stream" });
    const events: Array<Record<string, unknown>> = [
      { type: "response.created", response: { ...completed(0), status: "in_progress", output: [], usage: null, tools: body.tools } },
      ...(compaction ? [{ type: "response.output_item.done", output_index: 0, item: compactionItem }] : []),
      { type: "response.output_item.added", output_index: compaction ? 1 : 0, item: { ...message, status: "in_progress", content: [] } },
      { type: "response.output_text.delta", output_index: compaction ? 1 : 0, content_index: 0, item_id: "msg_test", delta: text, logprobs: [] },
      ...annotations.map((annotation,annotation_index)=>({type:"response.output_text.annotation.added",output_index:compaction ? 1 : 0,content_index:0,item_id:"msg_test",annotation_index,annotation})),
      { type: "response.output_item.done", output_index: compaction ? 1 : 0, item: message },
      { type: "response.completed", response: completed(6) },
    ];
    events.forEach((event, index) => response.write(`event: ${String(event.type)}\ndata: ${JSON.stringify({ ...event, sequence_number: index })}\n\n`));
    response.end();
  }
}

class FakeAgentObservability {
  readonly url: string;
  readonly generations: Array<Record<string, unknown>> = [];
  readonly violations: string[] = [];
  private readonly server: ReturnType<typeof createServer>;

  private constructor(server: ReturnType<typeof createServer>, url: string) {
    this.server = server;
    this.url = url;
  }

  static async start(): Promise<FakeAgentObservability> {
    let fake: FakeAgentObservability;
    const server = createServer((request, response) => void fake.handle(request, response));
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (address == null || typeof address === "string") throw new Error("fake Agent Observability server did not bind TCP");
    fake = new FakeAgentObservability(server, `http://127.0.0.1:${address.port}`);
    return fake;
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server.close(() => resolve()));
  }

  async waitForGenerations(count: number): Promise<void> {
    await poll(async () => this.generations.length >= count, 10_000, `${count} Agent Observability generations`);
  }

  private async handle(request: IncomingMessage, response: ServerResponse): Promise<void> {
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    if (request.url !== "/api/v1/generations:export") this.violations.push(`path=${request.url}`);
    if (singleHeader(request.headers.authorization) !== "Bearer integration-agento11y-key") this.violations.push("authorization");
    if (singleHeader(request.headers["content-type"]) !== "application/json") this.violations.push("content-type");
    const payload = JSON.parse(Buffer.concat(chunks).toString()) as { generations?: Array<Record<string, unknown>> };
    const generations = payload.generations ?? [];
    if (generations.length === 0) this.violations.push("empty-generations");
    this.generations.push(...generations);
    response.writeHead(202, { "Content-Type": "application/json" });
    response.end(JSON.stringify({
      results: generations.map((generation) => ({ generation_id: generation.id, accepted: true })),
    }));
  }
}

async function collectGatewayStream(stream: ReadableStream<{ type: string; delta?: string }>): Promise<Array<{ type: string; delta?: string }>> {
  const reader = stream.getReader();
  const parts: Array<{ type: string; delta?: string }> = [];
  for (;;) {
    const next = await reader.read();
    if (next.done) return parts;
    parts.push(next.value);
  }
}

function sumPrometheusSamples(metrics: string, family: string, requiredLabels: string[]): number {
  let total = 0;
  for (const line of metrics.split("\n")) {
    if (!line.startsWith(`${family}{`) || !requiredLabels.every((label) => line.includes(label))) continue;
    const value = Number.parseFloat(line.slice(line.lastIndexOf(" ") + 1));
    assert.equal(Number.isFinite(value), true);
    total += value;
  }
  return total;
}

function rawProviderWireRequest(baseURL: string, text: string, modelID = "assistant", extraParts: readonly unknown[] = []): Promise<Response> {
  return fetch(`${baseURL}/language-model`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${TEST_TOKEN}`,
      "ai-language-model-specification-version": "4",
      "ai-language-model-id": modelID,
      "ai-language-model-streaming": "false",
    },
    body: JSON.stringify({
      prompt: [{ role: "user", content: [{ type: "text", text }, ...extraParts] }],
      maxOutputTokens: 32,
      temperature: 0.2,
    }),
  });
}

function singleHeader(value: string | string[] | undefined): string | undefined {
  return Array.isArray(value) ? value[0] : value;
}

function processLifecycleEvents(output: string): string[] {
  const events: string[] = [];
  for (const line of output.split("\n")) {
    let record: Record<string, unknown>;
    try {
      record = JSON.parse(line) as Record<string, unknown>;
    } catch {
      continue;
    }
    if (record["@message"] !== "gateway plugin lifecycle") continue;
    assert.equal(record["@level"], "info");
    assert.equal(typeof record.event, "string");
    events.push(record.event as string);
  }
  return events;
}

async function availablePort(): Promise<number> {
  const server = createNetServer();
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (address == null || typeof address === "string") throw new Error("port allocator did not bind TCP");
  const port = address.port;
  await new Promise<void>((resolve) => server.close(() => resolve()));
  return port;
}

async function poll(check: () => Promise<boolean>, timeoutMs: number, description: string): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (await check()) return;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error(`timed out waiting for ${description}`);
}

describe("provider approval continuation", () => {
  for (const fallback of [false, true]) for (const store of [false, true]) {
    it(`actual outputs continue approved denied mixed, fallback=${fallback}, store=${store}`, async () => {
      const openai = await FakeOpenAI.start(); openai.approvals = true;
      const anthropic = await FakeAnthropic.start(); anthropic.failureStatus = 503;
      const config = `providers:
  openai:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${openai.url}/v1
  anthropic:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${anthropic.url}
models:
  approvals:
    name: Approvals
    primary:
      provider: ${fallback ? "anthropic" : "openai"}
      model: backend-private
${fallback ? "    fallback:\n      - provider: openai\n        model: backend-private\n" : ""}`;
      let gateway: GatewayProcess | undefined;
      try {
        gateway = await GatewayProcess.start(binaryPath, "", [], {}, "access-token", config);
        const model = gateway.client()("approvals");
        for (const decisions of [[true,true], [false,false], [true,false], [true,true,true], [false,false,false], [true,false,true]]) {
          const local = decisions.length === 3;
          for (const path of ["ts-unary", "ts-stream", "ts-high-generate", "ts-high-stream", "go-unary", "go-stream", "go-high-generate", "go-high-stream"]) {
            if(local && !path.includes("high")) continue;
            let executions = 0;
            const localTool = tool({inputSchema:jsonSchema<Record<string,unknown>>({type:"object"}),needsApproval:true,execute:async()=>{executions++;return "local-result";}});
            const offset = openai.requests.length;
            const options: LanguageModelV4CallOptions = { prompt: [{role:"user",content:[{type:"text",text:local?"approval-local":"approval"}]}], providerOptions:{openai:{store}}, maxOutputTokens:64 };
            if (path.startsWith("go")) {
              const go = await captureGoClient(goClientBinaryPath,{baseURL:gateway.baseURL,serviceAccountToken:TEST_TOKEN,modelID:"approvals",mode:path.replace("go-","approval-"),decisions,options});
              assert.equal(go.error,undefined,JSON.stringify(go.error)); assert.equal(go.approvals.length,decisions.length);executions=go.executions;
            } else if (path.includes("high")) {
              const initial = {model,tools:{local:localTool,"mcp.lookup":{...localTool,needsApproval:false}},prompt:local?"approval-local":"approval",providerOptions:{openai:{store}},maxRetries:0};
              const first = path.endsWith("generate") ? await generateText(initial) : streamText(initial);
              const messages = (await first.response).messages;
              const approvals = messages.flatMap<any>(message => Array.isArray(message.content) ? message.content : []).filter((part:any)=>part.type==="tool-approval-request") as any[];
              assert.equal(approvals.length,decisions.length);
              const calls = messages.flatMap<any>(message=>Array.isArray(message.content)?message.content:[]).filter((part:any)=>part.type==="tool-call");
              for (const approval of approvals) {const call=calls.find((part:any)=>part.toolCallId===approval.toolCallId);if(call?.providerExecuted)call.providerOptions={...call.providerOptions,openai:{...call.providerOptions?.openai,approvalRequestId:approval.approvalId}};}
              const resumed = {model,tools:{local:localTool,"mcp.lookup":{...localTool,needsApproval:false}},messages:[...messages,{role:"tool" as const,content:approvals.map((part,index)=>({type:"tool-approval-response" as const,approvalId:part.approvalId,approved:decisions[index],providerExecuted:calls.find((call:any)=>call.toolCallId===part.toolCallId)?.providerExecuted}))}],providerOptions:{openai:{store}},maxRetries:0};
              const second = path.endsWith("generate") ? await generateText(resumed) : streamText(resumed);
              const nextMessages=await second.responseMessages;
              const mcpResults=nextMessages.flatMap<any>(message=>Array.isArray(message.content)?message.content:[]).filter((part:any)=>part.type==="tool-result"&&part.toolName==="mcp.lookup");
              const results=mcpResults.filter((part:any)=>part.output.type!=="execution-denied");
              const expectedDenied=path.endsWith("generate")?decisions.slice(0,2).filter(value=>!value).length:0;
              assert.equal(mcpResults.filter((part:any)=>part.output.type==="execution-denied").length,expectedDenied,path);
              assert.equal(results.length,decisions.slice(0,2).filter(Boolean).length);
              for(const result of results)assert.ok(calls.some((call:any)=>call.toolCallId===result.toolCallId));
              const third={...resumed,messages:[...resumed.messages,...nextMessages,{role:"user" as const,content:"third-turn"}]};
              if(path.endsWith("generate"))await generateText(third);else await streamText(third).consumeStream();
            } else {
              const streaming = path.endsWith("stream");
              const first: any[] = streaming ? await collectGatewayStream((await model.doStream(options)).stream) : (await model.doGenerate(options)).content;
              const approvals = first.filter(part=>part.type==="tool-approval-request"); assert.equal(approvals.length,2);
              const calls = first.filter(part=>part.type==="tool-call").map(part=>({type:"tool-call" as const,toolCallId:part.toolCallId,toolName:part.toolName,input:JSON.parse(part.input),providerExecuted:part.providerExecuted,providerOptions:part.providerMetadata}));
              for(const approval of approvals){const call=calls.find(part=>part.toolCallId===approval.toolCallId);assert.ok(call);call.providerOptions={...call.providerOptions,openai:{...call.providerOptions?.openai,approvalRequestId:approval.approvalId}};}
              const responses = approvals.map((part,index)=>({type:"tool-approval-response" as const,approvalId:part.approvalId,approved:decisions[index],reason:"",providerOptions:{openai:{extension:false}}}));
              const next: LanguageModelV4CallOptions = {...options,prompt:[...options.prompt,{role:"assistant",content:calls},{role:"tool",content:responses}]};
              const resumed:any[]=streaming?await collectGatewayStream((await model.doStream(next)).stream):(await model.doGenerate(next)).content;
              const results=resumed.filter(part=>part.type==="tool-result");assert.equal(results.length,decisions.filter(Boolean).length);
              for(const result of results){const approval=approvals.find(part=>part.toolCallId===result.toolCallId);assert.ok(approval);assert.equal(result.providerMetadata?.openai?.itemId,`result-${approval.approvalId}`);}
            }
            const requests = openai.requests.slice(offset); assert.equal(requests.length,path.includes("high")?3:2,path);
            const input = requests[1].body.input as any[];
            assert.deepEqual(input.filter(item=>item.type==="mcp_approval_response"),decisions.slice(0,2).map((approve,index)=>({type:"mcp_approval_response",approval_request_id:`approval-${index}`,approve})),path);
            for (let index=0;index<2;index++) assert.equal(input.some(item=>item.type==="item_reference"&&item.id===`approval-${index}`),store,path);
            assert.equal(executions,local&&decisions[2]?1:0,path);
            const localResult=input.find(item=>item.type==="function_call_output");
            if(local){assert.ok(localResult,path);assert.equal(localResult.call_id,"local-call");assert.equal(localResult.output,decisions[2]?"local-result":"Tool call execution denied.",path);} else assert.equal(localResult,undefined,path);
          }
        }
      } finally { await settleCleanup(...(gateway?[()=>gateway!.stop()]:[]),()=>openai.stop(),()=>anthropic.stop()); }
    });
  }
});

describe("approval commitment",()=>{
 it("does not replay onto fallback after approval output and a native stream failure",async()=>{
  const openai=await FakeOpenAI.start();openai.approvals=true;openai.approvalFailure=true;
  const anthropic=await FakeAnthropic.start();let gateway:GatewayProcess|undefined;
  const config=`providers:
  openai:
    type: openai
    apiKeyEnv: GATEWAY_TEST_OPENAI_KEY
    baseURL: ${openai.url}/v1
  anthropic:
    type: anthropic
    apiKeyEnv: GATEWAY_TEST_ANTHROPIC_KEY
    baseURL: ${anthropic.url}
models:
  approvals:
    name: Approvals
    primary:
      provider: openai
      model: backend-private
    fallback:
      - provider: anthropic
        model: backend-private
`;
  try{
   gateway=await GatewayProcess.start(binaryPath,"",[],{},"access-token",config);
   const options:LanguageModelV4CallOptions={prompt:[{role:"user",content:[{type:"text",text:"approval"}]}]};
   const ts=await collectGatewayStream((await gateway.client()("approvals").doStream(options)).stream);
   const go=await captureGoClient(goClientBinaryPath,{baseURL:gateway.baseURL,serviceAccountToken:TEST_TOKEN,modelID:"approvals",mode:"stream",options});
   for(const parts of [ts,go.parts]){assert.ok(parts.some((part:any)=>part.type==="tool-approval-request"));assert.ok(parts.some((part:any)=>part.type==="error"));}
   assert.equal(openai.requests.length,2);assert.equal(anthropic.requests.length,0);
  }finally{await settleCleanup(...(gateway?[()=>gateway!.stop()]:[]),()=>openai.stop(),()=>anthropic.stop());}
 });
});

it("registered nested result options reach native OpenAI through both clients and modes", async () => {
  const [native, gateway] = await startOpenAIGateway();
  try {
    const breakpoint = { mode: "explicit" };
    const options: LanguageModelV4CallOptions = { prompt: [{ role: "tool", content: [{ type: "tool-result", toolCallId: "call", toolName: "lookup", output: { type: "content", value: [
      { type: "text", text: "result", providerOptions: { openai: { promptCacheBreakpoint: breakpoint } } },
      { type: "file", data: { type: "data", data: "AQI=" }, mediaType: "image/png", providerOptions: { openai: { imageDetail: "high", promptCacheBreakpoint: breakpoint } } },
    ] } }] }] };
    for (const mode of ["generate", "stream"] as const) for (const client of ["ts", "go"]) {
      const offset = native.requests.length;
      if (client === "go") {
        const result = await captureGoClient(goClientBinaryPath, { baseURL: gateway.baseURL, serviceAccountToken: TEST_TOKEN, modelID: "openai", mode, options });
        assert.equal(result.error, undefined);
      } else if (mode === "generate") await gateway.client()("openai").doGenerate(options);
      else await collectGatewayStream((await gateway.client()("openai").doStream(options)).stream);
      const output = (native.requests[offset].body.input as any[]).find(item => item.type === "function_call_output").output;
      assert.deepEqual(output, [
        { type: "input_text", text: "result", prompt_cache_breakpoint: breakpoint },
        { type: "input_image", image_url: "data:image/png;base64,AQI=", detail: "high", prompt_cache_breakpoint: breakpoint },
      ]);
    }
  } finally { await settleCleanup(() => gateway.stop(), () => native.stop()); }
});
