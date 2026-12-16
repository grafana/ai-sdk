import assert from "node:assert/strict";
import { setTimeout as delay } from "node:timers/promises";
import { describe, it } from "node:test";
import { createGateway } from "@ai-sdk/gateway";
import type { LanguageModelV4CallOptions, LanguageModelV4StreamPart } from "@ai-sdk/provider";
import { streamText } from "ai";
import { fetchConfiguredModels } from "../../examples/configured-discovery";
import { bedrockFoundation, bedrockFoundationARN, bedrockListedProfileID, bedrockProfile, bedrockSignature, bedrockTestCredentials, bedrockThought, verifiesConverseSignature } from "./native-bedrock";
import type { startBedrock } from "./native-bedrock";
import { captureGoClient } from "./go-client-capture";

type Fake = Awaited<ReturnType<typeof startBedrock>>;
type Host = {
  baseURL: string;
  apiRoot: string;
  url: string;
  stderr: string;
  stop(): Promise<void>;
  metrics(): Promise<string>;
  credential(request: { kind: "access-policy" | "service"; service: string; namespace?: string } | { kind: "delegated"; service: string; identityType: "user"; uid: string; namespace: string }): Promise<string>;
};
type Harness = {
  token: string;
  internalService: string;
  namespace: string;
  audience: string;
  start(extraArgs?: string[], extraEnv?: Record<string, string>, mode?: "access-token" | "cloud-gateway"): Promise<{ fake: Fake; host: Host; fallback: { requests: unknown[]; failureStatus?: number }; close(): Promise<void> }>;
  capturePath(): string;
  observe(): Promise<{ url: string; generations: Record<string, unknown>[]; waitForGenerations(count: number): Promise<void>; stop(): Promise<void> }>;
};

const prompt: LanguageModelV4CallOptions["prompt"] = [{ role: "user", content: [{ type: "text", text: "bedrock question" }] }];
const options = { prompt, maxOutputTokens: 64, seed: 12 };
const tool = { type: "function", name: "weather", inputSchema: { type: "object", properties: { city: { type: "string" } } } } as const;

async function collect(stream: ReadableStream<LanguageModelV4StreamPart>) {
  const parts: LanguageModelV4StreamPart[] = [];
  const reader = stream.getReader();
  try {
    for (;;) {
      const next = await reader.read();
      if (next.done) return parts;
      parts.push(next.value);
    }
  } finally { reader.releaseLock(); }
}

function ssePayloads(body: string) {
  return body.split("\n").filter(line => line.startsWith("data: {")).map(line => JSON.parse(line.slice(6)));
}

export function registerBedrockCommandTests(harness: Harness) {
  const headers = { Authorization: `Bearer ${harness.token}`, "Content-Type": "application/json" };
  const client = (host: Host) => createGateway({ baseURL: host.baseURL, apiKey: harness.token });
  const capture = (host: Host, mode: string, modelID: string, opts: unknown = options) => captureGoClient(harness.capturePath(), { mode, modelID, options: opts, baseURL: host.baseURL, serviceAccountToken: harness.token });
  const request = (host: Host, model: string, streaming: boolean, body: unknown) => fetch(`${host.baseURL}/language-model`, {
    method: "POST", headers: { ...headers, "ai-language-model-specification-version": "4", "ai-language-model-id": model, "ai-language-model-streaming": String(streaming) },
    body: JSON.stringify(body), signal: AbortSignal.timeout(10_000),
  });

  const byokModel = `bedrock/${bedrockProfile}`;
  const byokFirst = { accessKeyId: "DUMMYBYOKFIRST", secretAccessKey: "dummy-first-bedrock-secret", region: "us-east-2" };
  const byokSecond = { accessKeyId: "DUMMYBYOKSECOND", secretAccessKey: "dummy-second-bedrock-secret", region: "us-east-2" };
  const byokCall = (text: string, accounts = [byokFirst, byokSecond]): LanguageModelV4CallOptions => ({
    ...options,
    prompt: [{ role: "user", content: [{ type: "text", text }] }],
    providerOptions: { gateway: { byok: { bedrock: accounts } }, amazonBedrock: { requestMetadata: { accessKeyId: "ordinary-app-value" } } },
  });
  const callKey = (call: Fake["requests"][number]) => String(call.headers.authorization).match(/Credential=([^/]+)\//)?.[1];
  const assertBYOKCalls = (calls: Fake["requests"], keys: string[], stream: boolean) => {
    assert.deepEqual(calls.map(callKey), keys);
    for (const call of calls) {
      assert.equal(call.path, `/model/${encodeURIComponent(bedrockProfile)}/converse${stream ? "-stream" : ""}`);
      assert.equal(call.headers.host, "bedrock-runtime.us-east-2.amazonaws.com");
      assert.match(String(call.headers.authorization), /\/us-east-2\/bedrock\/aws4_request,/);
      assert.equal(call.headers["x-amz-security-token"], undefined);
      assert.deepEqual(call.body.requestMetadata, { accessKeyId: "ordinary-app-value" });
      assert.doesNotMatch(JSON.stringify(call.body), /DUMMYBYOK|dummy-(first|second)-bedrock-secret|gateway/);
    }
  };

  describe("Cloud Bedrock request accounts through the authenticated plugin", () => {
    it("preserves selected native output, accounting and matching attempts for both clients", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        const credentials = [byokFirst.accessKeyId, byokFirst.secretAccessKey, byokSecond.accessKeyId, byokSecond.secretAccessKey];
        for (const streaming of [false, true]) {
          for (const language of ["ts", "go"] as const) {
            for (const status of [429, 503]) {
              fake.state.byokFailures.set(byokFirst.accessKeyId, { status, secret: byokFirst.secretAccessKey });
              const before = fake.requests.length;
              const accounts = [{ ...byokFirst, baseURL: "https://BEDROCK-RUNTIME.us-east-2.amazonaws.com/" }, byokSecond];
              const opts = byokCall(`${language}-success`, accounts);
              const model = client(host)(byokModel);
              const go = language === "go" ? await captureGoClient(harness.capturePath(), {
                baseURL: host.baseURL, serviceAccountToken: harness.token, modelID: byokModel, mode: streaming ? "stream" : "generate",
                options: { ...opts, providerOptions: { amazonBedrock: opts.providerOptions!.amazonBedrock } },
                gatewayOptions: { byok: { bedrock: accounts } },
              }) : undefined;
              if (go) assert.equal(go.error, undefined);
              const generated = !streaming ? (go?.result ?? await model.doGenerate(opts)) : undefined;
              const parts = streaming ? (go?.parts ?? await collect((await model.doStream(opts)).stream)) : undefined;
              const output = generated ?? parts;
              assert.match(JSON.stringify(output), /bedrock ok/);
              const done = generated ?? parts.at(-1);
              if (streaming) assert.equal(done.type, "finish");
              assert.equal(done.usage.raw.inputTokens, 8);
              assert.equal(done.usage.raw.cacheReadInputTokens, 2);
              assert.equal(done.usage.outputTokens.total, 4);
              if (streaming) assert.match(JSON.stringify(parts), /bedrock-native-id/);
              else assert.equal(done.providerMetadata.amazonBedrock.stopSequence, "synthetic-stop");
              const overview = done.providerMetadata.gateway.execution;
              assert.equal(overview.requestedModelId, byokModel);
              assert.equal(overview.canonicalModelId, undefined);
              assert.deepEqual(overview.attempts.map((attempt: any) => [attempt.provider, attempt.modelId, attempt.outcome, attempt.providerInstance]), [
                ["bedrock", bedrockProfile, "failed", undefined], ["bedrock", bedrockProfile, "selected", undefined],
              ]);
              assert.equal(overview.attempts[0].error.statusCode, status);
              assert.match(overview.attempts[0].error.message, /Bedrock capacity is busy/);
              assertBYOKCalls(fake.requests.slice(before), [byokFirst.accessKeyId, byokSecond.accessKeyId], streaming);
              for (const value of credentials) assert.ok(!JSON.stringify(overview).includes(value));
              if (generated) assert.match(JSON.stringify(generated.request), /DUMMYBYOKFIRST/);
            }
          }
        }
        const metrics = await host.metrics();
        assert.match(metrics, /model="byok"/);
        for (const value of credentials) {
          assert.ok(!metrics.includes(value));
          assert.ok(!host.stderr.includes(value));
        }
      } finally { await close(); }
    });

    it("isolates concurrent Cloud tenants and configured workload on the same model", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        const otherNamespace = "stacks-41557";
        const user = await host.credential({ kind: "delegated", service: "other-app", identityType: "user", uid: "bedrock-test-user", namespace: otherNamespace });
        const otherURL = `${host.apiRoot}/namespaces/${otherNamespace}`;
        assert.notEqual(otherURL, host.baseURL);
        const userModel = createGateway({ baseURL: otherURL, apiKey: user, headers: { "x-access-token": user } })(byokModel);
        const cap = await host.credential({ kind: "access-policy", service: harness.internalService });
        const tokenExchange = { CAPToken: cap, Namespace: harness.namespace, Audience: harness.audience, BaseURL: host.apiRoot, TokenExchangeURL: `${host.url}/platformhost/exchange` };
        const configured = (opts: unknown) => captureGoClient(harness.capturePath(), { mode: "generate", modelID: "assistant", tokenExchange, options: opts });
        const [serviceAccount, tenantUser, workload] = await Promise.all([
          capture(host, "stream", byokModel, byokCall("service-account-tenant", [byokFirst])),
          userModel.doGenerate(byokCall("user-tenant", [byokSecond])),
          configured(options),
        ]);
        assert.equal(serviceAccount.error, undefined);
        assert.equal(serviceAccount.parts.at(-1).type, "finish");
        assert.ok(tenantUser.content.some(part => part.type === "text" && part.text === "bedrock ok"));
        assert.equal(workload.error, undefined);
        const byText = new Map(fake.requests.map(call => [call.body.messages[0].content[0].text, call]));
        assert.equal(fake.requests.length, 3);
        const serviceCall = byText.get("service-account-tenant")!;
        const userCall = byText.get("user-tenant")!;
        const configuredCall = byText.get("bedrock question")!;
        assertBYOKCalls([serviceCall], [byokFirst.accessKeyId], true);
        assertBYOKCalls([userCall], [byokSecond.accessKeyId], false);
        assert.equal(callKey(configuredCall), bedrockTestCredentials.AWS_ACCESS_KEY_ID);
        assert.equal(configuredCall.headers["x-amz-security-token"], bedrockTestCredentials.AWS_SESSION_TOKEN);
        assert.ok((await configured(byokCall("configured-must-refuse"))).error);
        assert.equal((await fetch(`${host.baseURL}/config`, { headers })).status, 400);
        assert.equal(fake.requests.length, 3);
        const next = await userModel.doGenerate(byokCall("new-request", [byokFirst]));
        assert.ok(next.content.length);
        assertBYOKCalls(fake.requests.slice(3), [byokFirst.accessKeyId], false);
        assert.match(host.stderr, /user:bedrock-test-user/);
        assert.match(host.stderr, /service-account:/);
        assert.doesNotMatch(host.stderr, /DUMMYBYOK|dummy-(first|second)-bedrock-secret/);
      } finally { await close(); }
    });

    it("fails closed for missing, mismatched, and token-bearing accounts", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        for (const streaming of [false, true]) {
          for (const account of [
            undefined,
            { ...byokFirst, secretAccessKey: "" },
            { ...byokFirst, sessionToken: "dummy-rejected-token" },
            { ...byokFirst, baseURL: "https://bedrock-runtime.us-east-1.amazonaws.com" },
          ]) {
            const opts = account ? byokCall("must not send", [account]) : options;
            const res = await request(host, byokModel, streaming, opts);
            const body = await res.text();
            assert.equal(res.status, 400, body);
            assert.doesNotMatch(body, /dummy-rejected-token|DUMMYBYOK|dummy-first-bedrock-secret|amazonaws\.com|providerMetadata/);
            if (account && "sessionToken" in account) assert.match(body, /does not support sessionToken/);
          }
        }
        assert.equal(fake.requests.length, 0);
        const service = await host.credential({ kind: "service", service: harness.internalService, namespace: harness.namespace });
        const configuredHeaders = { ...headers, Authorization: `Bearer ${service}`, "X-Access-Token": service };
        for (const path of ["/v1/chat/completions", "/v1/messages"]) {
          const valid = { model: "assistant", messages: [{ role: "user", content: "route witness" }], max_tokens: 64 };
          const send = (value: unknown, requestHeaders: Record<string, string>) => fetch(`${host.baseURL}${path}`, { method: "POST", headers: requestHeaders, body: JSON.stringify(value) });
          const response = await send(valid, configuredHeaders);
          assert.equal(response.status, 200, await response.text());
          const before: number = fake.requests.length;
          for (const extra of [{}, { providerOptions: byokCall("no native call").providerOptions }]) {
            const result = await send({ ...valid, model: byokModel, ...extra }, headers);
            assert.equal(result.status, 400);
            const body = await result.json();
            assert.match(body.error.message, /invalid or unsupported request|invalid request|unsupported request/);
            assert.doesNotMatch(JSON.stringify(body), /DUMMYBYOK|dummy-first-bedrock-secret/);
            assert.equal(fake.requests.length, before);
          }
        }
        assert.equal(fake.requests.length, 2);
      } finally { await close(); }
    });

    it("replays signed reasoning with a new request account and refuses custom tool results before I/O", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        fake.state.scenario = "reasoning";
        const model = client(host)(byokModel);
        const first = streamText({ model, prompt: "remember", providerOptions: byokCall("remember", [byokFirst]).providerOptions });
        const response = await first.response;
        assert.equal(await first.reasoningText, bedrockThought);
        const second = streamText({
          model, messages: [{ role: "user", content: "remember" }, ...response.messages],
          providerOptions: byokCall("continue", [byokSecond]).providerOptions,
        });
        assert.equal(await second.text, "bedrock ok");
        assert.equal(await second.finishReason, "stop");
        assertBYOKCalls(fake.requests, [byokFirst.accessKeyId, byokSecond.accessKeyId], true);
        const assistant = fake.requests[1]!.body.messages.find((message: { role: string }) => message.role === "assistant");
        assert.deepEqual(assistant?.content.find((part: Record<string, unknown>) => part.reasoningContent), {
          reasoningContent: { reasoningText: { text: bedrockThought, signature: bedrockSignature } },
        });
        const withToolResult = (part: object) => ({
          ...byokCall("tool history", [byokSecond]), tools: [tool], prompt: [
            ...prompt,
            { role: "assistant", content: [{ type: "tool-call", toolCallId: "tool-1", toolName: "weather", input: {} }] },
            { role: "tool", content: [{ type: "tool-result", toolCallId: "tool-1", toolName: "weather", output: { type: "content", value: [part] } }] },
          ],
        });
        for (const streaming of [false, true]) {
          const before = fake.requests.length;
          const res = await request(host, byokModel, streaming, withToolResult({ type: "custom", providerOptions: { example: { secret: "custom-private-value" } } }));
          assert.equal(res.status, 400);
          assert.doesNotMatch(await res.text(), /custom-private-value/);
          assert.equal(fake.requests.length, before);
          const supported = await request(host, byokModel, streaming, withToolResult({ type: "text", text: "supported-tool-value" }));
          assert.equal(supported.status, 200);
          assert.match(await supported.text(), /bedrock ok/);
          assertBYOKCalls(fake.requests.slice(before), [byokSecond.accessKeyId], streaming);
          assert.match(JSON.stringify(fake.requests.at(-1)!.body.messages), /supported-tool-value/);
        }
      } finally { await close(); }
    });

    it("reports exhaustion in account order through both clients", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        fake.state.byokFailures.set(byokFirst.accessKeyId, { status: 429, secret: byokFirst.secretAccessKey });
        fake.state.byokFailures.set(byokSecond.accessKeyId, { status: 503, secret: byokSecond.secretAccessKey });
        const opts = byokCall("exhausted");
        const model = client(host)(byokModel);
        for (const streaming of [false, true]) {
          const before = fake.requests.length;
          let tsOverview: unknown;
          await assert.rejects(() => Promise.resolve(streaming ? model.doStream(opts) : model.doGenerate(opts)), (error: any) => {
            assert.equal(error.statusCode, 503);
            tsOverview = error.cause.data.providerMetadata.gateway.execution;
            return true;
          });
          const go = await capture(host, streaming ? "stream" : "generate", byokModel, opts);
          assert.equal(go.error.statusCode, 503);
          const overview = go.error.apiError.data.providerMetadata.gateway.execution;
          assert.deepEqual(overview.attempts.map((attempt: any) => [attempt.provider, attempt.outcome, attempt.error.statusCode]), [
            ["bedrock", "failed", 429], ["bedrock", "failed", 503],
          ]);
          assert.deepEqual(overview, tsOverview);
          assertBYOKCalls(fake.requests.slice(before), [byokFirst.accessKeyId, byokSecond.accessKeyId, byokFirst.accessKeyId, byokSecond.accessKeyId], streaming);
        }
      } finally { await close(); }
    });

    it("keeps request credentials out of capture and native diagnostics independently of capture policy", async () => {
      const observer = await harness.observe();
      try {
        const evidence: unknown[] = [];
        const signatures = new Set<string>();
        for (const captureEnabled of [false, true]) {
          const args = captureEnabled ? ["--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`, "--no-agento11y.tls"] : [];
          const { host, fake, close } = await harness.start(args, { GF_PLUGIN_AGENTO11Y_TOKEN: "dummy-exporter-key" }, "cloud-gateway");
          try {
            fake.state.byokFailures.set(byokFirst.accessKeyId, { status: 503, secret: byokFirst.secretAccessKey });
            for (const streaming of [false, true]) {
              fake.state.scenario = streaming ? "byok-late" : "early";
              const caller = await request(host, byokModel, streaming, { ...byokCall("private-request-text", [byokFirst]), includeRawChunks: true });
              const body = await caller.text();
              assert.equal(caller.status, streaming ? 200 : 503);
              const document = streaming ? ssePayloads(body).find(part => part.error?.data?.nativeError) : JSON.parse(body);
              assert.ok(document);
              const native = streaming ? document.error.data.nativeError : document.providerMetadata.gateway.execution.attempts[0].error;
              assert.equal(native.message, `${streaming ? "Capacity" : "Bedrock capacity"} is busy: [REDACTED] [REDACTED] [REDACTED]`);
              const signature = String(fake.requests.at(-1)?.headers.authorization).split("Signature=")[1]!;
              assert.ok(signature);
              signatures.add(signature);
              for (const secret of [byokFirst.accessKeyId, byokFirst.secretAccessKey, signature]) {
                assert.ok(!body.includes(secret));
                assert.ok(!(host.stderr + await host.metrics()).includes(secret));
              }
              evidence.push(native);
            }
          } finally { await close(); }
        }
        assert.deepEqual(evidence.slice(0, 2), evidence.slice(2));
        await observer.waitForGenerations(2);
        assert.equal(observer.generations.length, 2);
        const exported = JSON.stringify(observer.generations);
        assert.doesNotMatch(exported, /private-request-text|DUMMYBYOK|dummy-first-bedrock-secret|Capacity is busy/);
        for (const signature of signatures) assert.ok(!exported.includes(signature));
      } finally { await observer.stop(); }
    });

    it("does not advance on native nonretryable auth, committed failure, or cancellation", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        fake.state.byokFailures.set(byokFirst.accessKeyId, { status: 403, secret: byokFirst.secretAccessKey });
        const opts = byokCall("nonretryable");
        const go = await capture(host, "generate", byokModel, opts);
        assert.equal(go.error?.statusCode, 424);
        assertBYOKCalls(fake.requests, [byokFirst.accessKeyId], false);
        fake.state.byokFailures.clear();
        fake.state.scenario = "late";
        const model = client(host)(byokModel);
        const late = await collect((await model.doStream(byokCall("committed"))).stream);
        assert.ok(late.some(part => part.type === "text-delta"));
        assert.ok(late.some(part => part.type === "error"));
        assertBYOKCalls(fake.requests.slice(1), [byokFirst.accessKeyId], true);
        fake.state.scenario = "cancel-setup";
        const abort = new AbortController();
        const pending = model.doStream({ ...byokCall("canceled"), abortSignal: abort.signal });
        const aborted = assert.rejects(Promise.resolve(pending));
        for (let i = 0; i < 100 && fake.requests.length < 3; i++) await delay(20);
        abort.abort();
        await aborted;
        for (let i = 0; i < 100 && !fake.state.canceled; i++) await delay(20);
        assert.ok(fake.state.canceled);
        assertBYOKCalls(fake.requests.slice(2), [byokFirst.accessKeyId], true);
      } finally { await close(); }
    });
  });

  describe("saved Bedrock through the authenticated plugin", () => {
    const pair = (name: string, sessionToken?: string) => ({
      accessKeyId: `saved-access-${name}`, secretAccessKey: `saved-secret-${name}`, ...(sessionToken ? { sessionToken } : {}),
    });
    const fallbackID = "amazon.nova-lite-v1:0";
    const authFor = (token: string, access = false): Record<string, string> => ({
      ...headers, Authorization: `Bearer ${token}`, ...(access ? { "X-Access-Token": token } : {}),
    });
    async function save(baseURL: string, token: string, value: ReturnType<typeof pair>, method = "POST", backup = false, access = false, serveAllModels = false) {
      const profile = { provider: "aws-east", model: bedrockProfile };
      const second = { provider: "aws-backup", model: fallbackID };
      const payload = {
        apiVersion: "aigateway.ext.grafana.app/v1alpha1", kind: "ModelCatalog", metadata: { name: "team" },
        spec: {
          providers: {
            "aws-east": { type: "bedrock", region: "us-east-2", ...(serveAllModels ? { serveAllModels } : {}) },
            ...(backup ? { "aws-backup": { type: "bedrock", region: "us-east-2" } } : {}),
          },
          models: { "saved-balanced": { name: "Saved", aliases: ["assistant"], primary: profile, ...(backup ? { fallback: [second] } : {}) } },
        },
        secure: {
          "aws-east": { create: JSON.stringify(value) },
          ...(backup ? { "aws-backup": { create: JSON.stringify(pair("backup")) } } : {}),
        },
      };
      const path = `${baseURL}/modelcatalogs${method === "PUT" ? "/team" : ""}`;
      const response = await fetch(path, { method, headers: authFor(token, access), body: JSON.stringify(payload), signal: AbortSignal.timeout(10_000) });
      const text = await response.text();
      assert.doesNotMatch(text, /saved-(?:access|secret|session)-/);
      assert.equal(response.status, method === "PUT" ? 200 : 201, text);
      return `${baseURL}/modelcatalogs/team`;
    }
    const keyOf = (call: Pick<Fake["requests"][number], "headers">) => String(call.headers.authorization).match(/^AWS4-HMAC-SHA256 Credential=([^/]+)\/\d{8}\/us-east-2\/bedrock\/aws4_request,/)?.[1];

    it("isolates colliding tenant aliases and rotates the bundle used by both registered clients", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        const otherNamespace = "stacks-41557";
        const [tokenA, tokenB] = await Promise.all([harness.namespace, otherNamespace].map(namespace =>
          host.credential({ kind: "service", service: harness.internalService, namespace })));
        const baseB = `${host.apiRoot}/namespaces/${otherNamespace}`;
        const [a, b] = await Promise.all([
          save(host.baseURL, tokenA, pair("tenant-a", "saved-session-a"), "POST", false, true, true),
          save(baseB, tokenB, pair("tenant-b-denied-test"), "POST", false, true),
        ]);
        const denied = await fetch(`${b}/config`, { headers: authFor(tokenA, true) });
        assert.equal(denied.status, 403);
        const discovery = await fetchConfiguredModels({ baseURL: a, headers: authFor(tokenA, true) });
        const configured = discovery.models.find(row => row.id === "saved-balanced");
        assert.deepEqual(configured?.gateway?.primary, { provider: "bedrock", providerInstance: "aws-east", providerModelId: bedrockProfile });
        const deniedInventory = await fetch(`${b}/available-models?provider=aws-east`, { method: "POST", headers: authFor(tokenA, true) });
        assert.equal(deniedInventory.status, 403);
        const check = async (path: string, token: string, accepted: boolean) => {
          const inventory = await fetch(`${path}/available-models?provider=aws-east`, { method: "POST", headers: authFor(token, true) });
          assert.equal(inventory.status, 200);
          assert.equal(inventory.headers.get("cache-control"), "no-store");
          assert.deepEqual(await inventory.json(), accepted
            ? { status: "ok", modelIds: [bedrockFoundation, bedrockProfile, bedrockFoundationARN, bedrockListedProfileID] }
            : { status: "refused", modelIds: [] });
          const health = await fetch(`${path}/health`, { method: "POST", headers: authFor(token, true) });
          assert.equal(health.status, 200);
          assert.equal(health.headers.get("cache-control"), "no-store");
          assert.deepEqual(await health.json(), { providers: { "aws-east": accepted ? "ok" : "refused" }, models: { "saved-balanced": { primary: accepted ? "ok" : "notChecked", fallback: [] } } });
        };
        await Promise.all([check(a, tokenA, true), check(b, tokenB, false)]);
        const metadata = await createGateway({ baseURL: a, apiKey: tokenA, headers: { "X-Access-Token": tokenA } }).getAvailableModels();
        assert.ok(metadata.models.some(row => row.id === `aws-east/${bedrockFoundation}`));
        const goDiscovery = await captureGoClient(harness.capturePath(), { baseURL: a, accessToken: tokenA, mode: "discovery" });
        assert.equal(goDiscovery.error, undefined);
        assert.deepEqual(goDiscovery.models, discovery.models);
        const listingKeys = fake.listings.map(keyOf);
        assert.equal(listingKeys.filter(key => key === "saved-access-tenant-a").length, 9);
        assert.equal(listingKeys.filter(key => key === "saved-access-tenant-b-denied-test").length, 4);
        assert.ok(fake.listings.every(call => call.headers["x-amz-security-token"] === (keyOf(call) === "saved-access-tenant-a" ? "saved-session-a" : undefined)));
        const savedHostA = { ...host, baseURL: a };
        const rejected = await fetch(`${savedHostA.baseURL}/language-model`, {
          method: "POST", headers: {
            ...authFor(tokenA, true), "ai-language-model-specification-version": "4",
            "ai-language-model-id": "assistant", "ai-language-model-streaming": "false",
          },
          body: JSON.stringify({ ...options, providerOptions: { gateway: { byok: { bedrock: [pair("request-only")] } } } }),
          signal: AbortSignal.timeout(10_000),
        });
        assert.equal(rejected.status, 400);
        assert.doesNotMatch(await rejected.text(), /request-only/);
        assert.equal(fake.requests.length, 0);
        const model = createGateway({ baseURL: a, apiKey: tokenA, headers: { "X-Access-Token": tokenA } })("assistant");
        const [unary, go] = await Promise.all([
          model.doGenerate(options),
          captureGoClient(harness.capturePath(), { mode: "stream", modelID: "assistant", options, baseURL: b, accessToken: tokenB }),
        ]);
        assert.match(JSON.stringify(unary.content), /bedrock ok/);
        assert.equal(go.error, undefined);
        assert.match(JSON.stringify(go.parts), /bedrock ok/);
        assert.deepEqual(fake.requests.map(keyOf).sort(), ["saved-access-tenant-a", "saved-access-tenant-b-denied-test"]);
        for (const call of fake.requests) {
          const fromA = keyOf(call) === "saved-access-tenant-a";
          assert.equal(call.path, `/model/${encodeURIComponent(bedrockProfile)}/converse${fromA ? "" : "-stream"}`);
          assert.equal(call.headers["x-amz-security-token"], fromA ? "saved-session-a" : undefined);
        }
        await save(host.baseURL, tokenA, pair("rotated"), "PUT", false, true, true);
        assert.equal((await fetch(`${a}/config`, { headers: authFor(tokenA, true) })).status, 200);
        assert.equal(keyOf(fake.listings.at(-1)!), "saved-access-rotated");
        assert.equal(fake.listings.at(-1)?.headers["x-amz-security-token"], undefined);
        const parts = await collect((await model.doStream(options)).stream);
        assert.ok(parts.some(part => part.type === "text-delta"));
        assert.equal(keyOf(fake.requests[2]), "saved-access-rotated");
        assert.equal(fake.requests[2].headers["x-amz-security-token"], undefined);
      } finally { await close(); }
    });

    it("keeps three credential sources separate for one native model", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        const service = await host.credential({ kind: "service", service: harness.internalService, namespace: harness.namespace });
        const savedURL = await save(host.baseURL, service, pair("isolated", "saved-session-isolated"), "POST", false, true);
        const configured = createGateway({ baseURL: host.baseURL, apiKey: service, headers: { "x-access-token": service } })("assistant");
        const saved = createGateway({ baseURL: savedURL, apiKey: service, headers: { "x-access-token": service } })("assistant");
        const byok = client(host)(byokModel);
        const marker = (text: string) => ({ ...options, prompt: [{ role: "user", content: [{ type: "text", text }] }] } satisfies LanguageModelV4CallOptions);
        await Promise.all([
          configured.doGenerate(marker("configured")),
          saved.doGenerate(marker("saved")),
          byok.doGenerate(byokCall("request", [byokFirst])),
        ]);
        const actual = new Map(fake.requests.map(call => [call.body.messages[0].content[0].text, [keyOf(call), call.headers["x-amz-security-token"]]]));
        assert.deepEqual(actual, new Map([
          ["configured", [bedrockTestCredentials.AWS_ACCESS_KEY_ID, bedrockTestCredentials.AWS_SESSION_TOKEN]],
          ["saved", ["saved-access-isolated", "saved-session-isolated"]],
          ["request", [byokFirst.accessKeyId, undefined]],
        ]));
        assert.equal(fake.requests.length, 3);
        const secrets = new Map([
          ["configured", bedrockTestCredentials.AWS_SECRET_ACCESS_KEY],
          ["saved", "saved-secret-isolated"],
          ["request", byokFirst.secretAccessKey],
        ]);
        for (const call of fake.requests) {
          const label = call.body.messages[0].content[0].text;
          const secret = secrets.get(label);
          assert.ok(secret, "every fixture call must identify its expected credential source");
          assert.equal(call.path, `/model/${encodeURIComponent(bedrockProfile)}/converse`);
          assert.ok(verifiesConverseSignature(call, secret), `${label} must sign with its own secret`);
          assert.ok(!verifiesConverseSignature(call, "mismatched-test-secret"));
        }
        for (const model of [configured, saved]) {
          await assert.rejects(() => Promise.resolve(model.doGenerate(byokCall("wrong source", [byokFirst]))), { statusCode: 400 });
        }
        await assert.rejects(() => Promise.resolve(byok.doGenerate(options)), { statusCode: 400 });
        assert.equal(fake.requests.length, 3);
      } finally { await close(); }
    });

    const savedEvidence = async (captureEnabled: boolean) => {
      const observer = captureEnabled ? await harness.observe() : undefined;
      const args = observer ? ["--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`, "--no-agento11y.tls"] : [];
      const { host, fake, close } = await harness.start(args, { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-saved-agento11y-key" });
      try {
        const credential = pair("evidence", "saved-session-evidence");
        const baseURL = await save(host.baseURL, harness.token, credential);
        const savedHost = { ...host, baseURL };
        const model = client(savedHost)("assistant");
        fake.state.scenario = "reasoning";
        const go = await capture(savedHost, "reasoning-replay", "assistant");
        assert.equal(go.error, undefined);
        assert.equal(fake.requests.length, 2);
        assert.match(JSON.stringify(fake.requests[1].body.messages), new RegExp(bedrockSignature));
        const custom = { ...options, tools: [tool], prompt: [
          ...prompt,
          { role: "assistant", content: [{ type: "tool-call", toolCallId: "call", toolName: "weather", input: {} }] },
          { role: "tool", content: [{ type: "tool-result", toolCallId: "call", toolName: "weather", output: { type: "content", value: [{ type: "custom", providerOptions: { example: { secret: "custom-private-value" } } }] } }] },
        ] };
        const refused = await request(savedHost, "assistant", false, custom);
        assert.equal(refused.status, 400);
        assert.doesNotMatch(await refused.text(), /custom-private-value/);
        assert.equal(fake.requests.length, 2);

        fake.state.scenario = "cancel";
        const abort = new AbortController();
        const reader = (await model.doStream({ ...options, abortSignal: abort.signal })).stream.getReader();
        for (let part = await reader.read(); part.value?.type !== "text-delta"; part = await reader.read()) {
          assert.equal(part.done, false);
        }
        abort.abort();
        await reader.cancel().catch(() => {});
        for (let i = 0; i < 100 && !fake.state.canceled; i++) await delay(10);
        assert.equal(fake.state.canceled, true);

        fake.state.echoCredentials = credential;
        const evidence: unknown[] = [];
        for (const [scenario, streaming, expected] of [["echo", false, "Capacity is busy"], ["echo", true, "Capacity is busy"], ["expired-saved-session", false, "AWS authentication failed"]] as const) {
          fake.state.scenario = scenario;
          const failed = await request(savedHost, "assistant", streaming, { ...options, includeRawChunks: true });
          const body = await failed.text();
          assert.ok(body.includes(expected));
          const signature = String(fake.requests.at(-1)?.headers.authorization).split("Signature=")[1];
          assert.ok(signature);
          for (const value of [...Object.values(credential), signature]) {
            assert.equal(body.includes(value), false);
            assert.equal((host.stderr + await host.metrics()).includes(value), false);
          }
          const failure = streaming ? ssePayloads(body).find(part => part.error?.data?.nativeError) : JSON.parse(body);
          assert.ok(failure);
          evidence.push(streaming ? failure.error : failure.providerMetadata?.gateway?.execution);
        }
        await host.stop();
        if (observer) {
          const captured = JSON.stringify(observer.generations);
          assert.doesNotMatch(captured, /saved-(access|secret|session)-/);
        }
        return evidence;
      } finally {
        await close();
        await observer?.stop();
      }
    };

    it("preserves reasoning replay and safe failure evidence for a saved session with capture off or on", async () => {
      assert.deepEqual(await savedEvidence(false), await savedEvidence(true));
    });

    it("uses only saved fallbacks and never replays committed tool output", async () => {
      const { host, fake, fallback, close } = await harness.start();
      try {
        const baseURL = await save(host.baseURL, harness.token, pair("primary"), "POST", true);
        const model = createGateway({ baseURL, apiKey: harness.token })("assistant");
        fake.state.scenario = "early-first";
        const success = await model.doGenerate(options);
        const evidence = success.providerMetadata?.gateway?.execution;
        assert.match(JSON.stringify(evidence), /"canonicalModelId":"saved-balanced"/);
        assert.match(JSON.stringify(evidence), /"providerInstance":"aws-backup"/);
        assert.deepEqual(fake.requests.map(keyOf), ["saved-access-primary", "saved-access-backup"]);
        fake.state.scenario = "tool-then-fail";
        const parts = await collect((await model.doStream({ ...options, tools: [tool] })).stream);
        assert.ok(parts.some(part => part.type === "tool-call"));
        assert.ok(parts.some(part => part.type === "error"));
        assert.deepEqual(fake.requests.map(keyOf), ["saved-access-primary", "saved-access-backup", "saved-access-primary"]);
        assert.equal(fallback.requests.length, 0);
        fake.state.scenario = "tool";
        const endpoints = [
          ["chat/completions", { max_completion_tokens: 64, messages: [{ role: "user", content: "weather" }], tools: [{ type: "function", function: { name: "weather", parameters: tool.inputSchema } }] }],
          ["messages", { max_tokens: 64, messages: [{ role: "user", content: "weather" }], tools: [{ name: "weather", input_schema: tool.inputSchema }] }],
        ] as const;
        for (const [route, body] of endpoints) {
          const result = await fetch(`${baseURL}/v1/${route}`, { method: "POST", headers, body: JSON.stringify({ model: "assistant", ...body }) });
          const text = await result.text();
          assert.equal(result.status, 200, text);
          assert.match(text, /bedrock-tool-1/);
          assert.equal(keyOf(fake.requests.at(-1)!), "saved-access-primary");
        }
        fake.state.scenario = "success";
        for (const controls of [{ only: ["bedrock"] }, { models: ["assistant"], order: ["bedrock"] }]) {
          const unary = await model.doGenerate({ ...options, providerOptions: { gateway: controls } });
          assert.ok(unary.content.some(part => part.type === "text" && part.text === "bedrock ok"));
          assert.equal(keyOf(fake.requests.at(-1)!), "saved-access-primary");
        }
        await host.stop();
        assert.doesNotMatch(host.stderr, /"event":"gateway_physical_attempt"/);
      } finally { await close(); }
    });
  });

  describe("operator Bedrock Converse through the authenticated plugin", () => {
    it("discovers and signs a listed inference profile for pinned TS and independent Go clients", async () => {
      const { host, fake, close } = await harness.start();
      try {
        const unauthorized = await fetch(`${host.baseURL}/config`);
        assert.equal(unauthorized.status, 401);
        const discovery = await fetchConfiguredModels({ baseURL: host.baseURL, headers });
        const goDiscovery = await capture(host, "discovery", "assistant");
        assert.deepEqual(goDiscovery.models, discovery.models);
        const found = discovery.models.find(model => model.id === "balanced");
        assert.ok(found?.gateway?.aliases.includes("assistant"));
        assert.deepEqual(found?.gateway?.primary, { provider: "bedrock", providerInstance: "aws-east", providerModelId: bedrockProfile });
        assert.equal(fake.requests.length, 0);
        const nativeOptions = {
          ...options,
          providerOptions: { amazonBedrock: { serviceTier: "priority", requestMetadata: { purpose: "comparison" }, guardrailConfig: { guardrailIdentifier: "testguard", guardrailVersion: "1", trace: "enabled" } } },
        };
        const model = client(host)("assistant");
        const unary = await model.doGenerate(nativeOptions);
        const stream = await collect((await model.doStream(nativeOptions)).stream);
        const goUnary = await capture(host, "generate", "assistant", nativeOptions);
        const goStream = await capture(host, "stream", "assistant", nativeOptions);
        assert.equal(goUnary.error, undefined);
        assert.equal(goStream.error, undefined);
        assert.match(JSON.stringify(goUnary), /bedrock ok/);
        assert.match(JSON.stringify(goStream.parts), /bedrock ok/);
        assert.ok(unary.content.some(part => part.type === "text" && part.text === "bedrock ok"));
        assert.match(JSON.stringify(unary.warnings), /seed/);
        assert.match(JSON.stringify(unary.usage), /cacheRead/);
        assert.deepEqual(unary.providerMetadata?.amazonBedrock?.stopSequence, "synthetic-stop");
        assert.match(JSON.stringify(unary.providerMetadata?.gateway), /"providerInstance":"aws-east"/);
        assert.match(JSON.stringify(stream), /bedrock-native-id/);
        assert.match(JSON.stringify(stream), /seed/);
        assert.match(JSON.stringify(stream.at(-1)), /"type":"finish"/);
        assert.equal(fake.requests.length, 4);
        for (const [index, call] of fake.requests.entries()) {
          assert.equal(call.path, `/model/${encodeURIComponent(bedrockProfile)}/converse${index % 2 ? "-stream" : ""}`);
          assert.equal(call.headers.host, "bedrock-runtime.us-east-2.amazonaws.com");
          assert.match(String(call.headers.authorization), /^AWS4-HMAC-SHA256 Credential=DUMMYBEDROCKACCESS\/\d{8}\/us-east-2\/bedrock\/aws4_request,/);
          assert.equal(call.headers["x-amz-security-token"], bedrockTestCredentials.AWS_SESSION_TOKEN);
          assert.deepEqual(call.body.messages, [{ role: "user", content: [{ text: "bedrock question" }] }]);
          assert.equal(call.body.inferenceConfig.maxTokens, 64);
          assert.deepEqual(call.body.serviceTier, { type: "priority" });
          assert.deepEqual(call.body.requestMetadata, { purpose: "comparison" });
          assert.equal(call.body.guardrailConfig.guardrailIdentifier, "testguard");
        }
        for (const selector of ["bedrock/amazon.nova-lite-v1:0", "aws-east/amazon.nova-lite-v1:0"]) {
          assert.equal((await request(host, selector, false, options)).ok, false);
        }
        const byok = await request(host, "assistant", false, { ...options, providerOptions: { gateway: { byok: { bedrock: [{ accessKeyId: "dummy-tenant", secretAccessKey: "dummy-request" }] } } } });
        assert.equal(byok.ok, false);
        assert.equal(fake.requests.length, 4);
      } finally { await close(); }
    });

    it("limits Cloud workload access to configured-account callers", async () => {
      const { host, fake, close } = await harness.start([], {}, "cloud-gateway");
      try {
        const go = (settings: Record<string, unknown>) => captureGoClient(harness.capturePath(), settings);
        const cap = await host.credential({ kind: "access-policy", service: harness.internalService });
        const tokenExchange = { CAPToken: cap, Namespace: harness.namespace, Audience: harness.audience, BaseURL: host.apiRoot, TokenExchangeURL: `${host.url}/platformhost/exchange` };
        const discovery = await go({ mode: "discovery", tokenExchange });
        assert.equal(discovery.error, undefined);
        assert.match(JSON.stringify(discovery.models), /aws-east/);
        const generated = await go({ mode: "generate", modelID: "assistant", tokenExchange, options });
        assert.equal(generated.error, undefined);
        assert.equal(fake.requests.length, 1);
        assert.ok((await go({ mode: "generate", modelID: "assistant", tokenExchange, options: {
          ...options, providerOptions: { gateway: { byok: { anthropic: [{ apiKey: "dummy-request" }] } } },
        } })).error);
        const byok = await request(host, "bedrock/amazon.nova-lite-v1:0", false, {
          ...options, providerOptions: { gateway: { byok: { bedrock: [{ accessKeyId: "dummy-tenant", secretAccessKey: "dummy-request", region: "us-east-2" }] } } },
        });
        assert.equal(byok.ok, true);
        assert.equal(fake.requests.length, 2);
        assert.equal(callKey(fake.requests[1]!), "dummy-tenant");
        assert.equal(fake.requests[1]!.headers["x-amz-security-token"], undefined);
        assert.doesNotMatch(JSON.stringify(fake.requests), /dummy-request/);
      } finally { await close(); }
    });

    it("replays signed reasoning and refuses unsupported custom results before native I/O", async () => {
      const { host, fake, close } = await harness.start();
      try {
        fake.state.scenario = "reasoning";
        const model = client(host)("assistant");
        const first = streamText({ model, prompt: "remember", maxOutputTokens: 64 });
        const response = await first.response;
        assert.equal(await first.reasoningText, bedrockThought);
        const second = streamText({ model, messages: [{ role: "user", content: "remember" }, ...response.messages], maxOutputTokens: 64 });
        await second.consumeStream();
        const go = await capture(host, "reasoning-replay", "assistant", options);
        assert.equal(go.error, undefined);
        assert.equal(fake.requests.length, 4);
        for (const call of [fake.requests[1], fake.requests[3]]) {
          const assistant = call.body.messages.find((message: { role: string }) => message.role === "assistant");
          assert.deepEqual(assistant.content.find((part: Record<string, unknown>) => part.reasoningContent), { reasoningContent: { reasoningText: { text: bedrockThought, signature: bedrockSignature } } });
        }
        const custom = {
          ...options, tools: [tool], prompt: [
            ...prompt,
            { role: "assistant", content: [{ type: "tool-call", toolCallId: "tool-1", toolName: "weather", input: {} }] },
            { role: "tool", content: [{ type: "tool-result", toolCallId: "tool-1", toolName: "weather", output: { type: "content", value: [{ type: "custom", providerOptions: { example: { secret: "custom-private-value" } } }] } }] },
          ],
        };
        for (const streaming of [false, true]) {
          const response = await request(host, "assistant", streaming, custom);
          const failure = await response.text();
          assert.equal(response.status, 400, failure);
          assert.doesNotMatch(failure, /custom-private-value|secret/);
          assert.equal(fake.requests.length, 4);
        }
      } finally { await close(); }
    });

    it("protects only consumed option overrides and preserves mapped native tools", async () => {
      const { host, fake, close } = await harness.start();
      try {
        const rawTool = { tools: [{ toolSpec: { name: "hidden" } }] };
        for (const body of [
          { ...options, providerOptions: { amazonBedrock: { toolConfig: rawTool } } },
          { ...options, providerOptions: { amazonBedrock: null, bedrock: { messages: [] } } },
          { ...options, providerOptions: { amazonBedrock: { additionalModelRequestFields: { tools: [{ name: "hidden" }] } } } },
          { ...options, providerOptions: { amazonBedrock: { outputConfig: { textFormat: { type: "json_schema" } } } } },
          { ...options, headers: { "X-AmZ-Security-Token": "fake-caller-session" } },
          { ...options, headers: { "cOnTeNt-EnCoDiNg": "gzip" } },
        ]) {
          for (const stream of [false, true]) {
            const response = await request(host, "assistant", stream, body);
            const text = await response.text();
            assert.equal(response.status, 400, text);
            assert.doesNotMatch(text, /hidden|fake-caller-session/);
          }
        }
        assert.equal(fake.requests.length, 0);
        const good = await request(host, "assistant", false, {
          ...options, tools: [tool], headers: { "X-Amzn-Bedrock-Example": "application-header" },
          providerOptions: { amazonBedrock: { toolConfig: rawTool, outputConfig: { effort: "low" }, requestMetadata: { messages: "opaque" } }, bedrock: { messages: [] } },
        });
        assert.equal(good.status, 200, await good.text());
        assert.equal(fake.requests[0].headers["x-amzn-bedrock-example"], "application-header");
        assert.equal(fake.requests[0].body.toolConfig.tools[0].toolSpec.name, "weather");
        assert.deepEqual(fake.requests[0].body.outputConfig, { effort: "low" });
        assert.deepEqual(fake.requests[0].body.requestMetadata, { messages: "opaque" });
      } finally { await close(); }
    });

    it("does not use incomplete HTTP response bytes as a native failure", async () => {
      const { host, fake, fallback, close } = await harness.start();
      try {
        fake.state.scenario = "incomplete-error";
        for (const stream of [false, true]) {
          const response = await request(host, "bedrock-first", stream, options);
          const body = await response.text();
          assert.equal(response.ok, false, body);
          assert.match(body, /incomplete HTTP response body/);
          assert.match(body, /"statusCode":400/);
          assert.doesNotMatch(body, /incomplete-native-prose|incomplete-native-code|ThrottlingException/);
        }
        assert.equal(fake.requests.length, 2);
        assert.equal(fallback.requests.length, 0, "a partial body cannot make HTTP 400 retryable");
      } finally { await close(); }
    });

    it("preserves ordinary raw content and sanitizes only native diagnostics", async () => {
      const { host, fake, close } = await harness.start();
      try {
        const model = client(host)("assistant");
        fake.state.scenario = "ordinary-raw";
        const parts = await collect((await model.doStream({ ...options, includeRawChunks: true })).stream);
        const value = fake.requests.at(-1)?.headers["x-amz-date"];
        assert.equal(typeof value, "string");
        assert.ok(parts.some(part => part.type === "text-delta" && part.delta === value));
        const raw = parts.flatMap(part => part.type === "raw" ? [part.rawValue as Record<string, any>] : []);
        assert.equal(raw.find(frame => frame?.contentBlockDelta)?.contentBlockDelta.delta.text, value);
        assert.deepEqual(raw.find(frame => frame?.metadata)?.metadata.application, { type: "InvalidSignatureException", date: value });

        fake.state.scenario = "echo";
        const echoed = await collect((await model.doStream({ ...options, includeRawChunks: true })).stream);
        const exceptions = echoed.flatMap(part => part.type === "raw" ? [(part.rawValue as Record<string, any>)?.serviceUnavailableException] : []).filter(Boolean);
        assert.equal(exceptions.length, 1);
        assert.match(exceptions[0].message, /Capacity is busy: \[REDACTED\]/);
        assert.deepEqual(exceptions[0].nested, { value: "[REDACTED]" });
        assert.doesNotMatch(JSON.stringify(exceptions), /dummy-bedrock-session|other-private-header/);

        fake.state.scenario = "ordinary-exception";
        const ordinary = await request(host, "assistant", true, options);
        const detail = ssePayloads(await ordinary.text()).find(part => part.error?.data?.nativeError)?.error.data.nativeError;
        assert.deepEqual(detail, { message: "Capacity is busy", type: "InvalidSignatureException", code: "capacity", statusCode: 503 });

        fake.state.scenario = "auth-error";
        for (const includeRawChunks of [false, true]) {
          const response = await request(host, "assistant", true, { ...options, includeRawChunks });
          const body = await response.text();
          assert.match(body, /AWS authentication failed/);
          assert.doesNotMatch(body, /private-auth-source/);
          assert.equal(body.includes('"type":"raw"'), includeRawChunks);
        }
        const response = await request(host, "assistant", false, options);
        const body = await response.text();
        assert.match(body, /AWS authentication failed/);
        assert.doesNotMatch(body, /private-auth-source/);
      } finally { await close(); }
    });

    it("handles binary stream commitment, large streams, frame limits, and cancellation", async () => {
      const { host, fake, fallback, close } = await harness.start();
      try {
        const model = client(host)("primary-alias");
        const bedrock = { provider: "bedrock", providerInstance: "aws-east", modelId: bedrockProfile };
        const direct = { provider: "anthropic", providerInstance: "direct", modelId: "backend-private" };
        const checkCounts = (bedrockCalls: number, directCalls: number) => assert.deepEqual([fake.requests.length, fallback.requests.length], [bedrockCalls, directCalls]);
        const expected = {
          requestedModelId: "primary-alias", canonicalModelId: "bedrock-first",
          attempts: [
            { ...bedrock, outcome: "failed", error: { code: "capacity", message: "Capacity is busy", statusCode: 503, type: "ServiceUnavailableException" } },
            { ...direct, outcome: "selected" },
          ],
        };
        fake.state.scenario = "early";
        const recovered = await model.doGenerate(options);
        assert.deepEqual(recovered.providerMetadata?.gateway?.execution, expected);
        checkCounts(1, 1);
        const fallbackPrompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "normal-stream" }] }];
        const streamFallback = await collect((await model.doStream({ ...options, prompt: fallbackPrompt })).stream);
        const finish = streamFallback.find(part => part.type === "finish");
        assert.deepEqual(finish?.providerMetadata?.gateway?.execution, expected);
        checkCounts(2, 2);
        fake.state.scenario = "success";
        let nativeCount = 2;
        for (const control of [{ order: ["bedrock"] }, { only: ["bedrock"] }]) {
          const routed = await client(host)("bedrock-second").doGenerate({ ...options, providerOptions: { gateway: control } });
          assert.deepEqual(routed.providerMetadata?.gateway?.execution, {
            requestedModelId: "bedrock-second", canonicalModelId: "bedrock-second", attempts: [{ ...bedrock, outcome: "selected" }],
          });
          checkCounts(++nativeCount, 2);
        }
        fake.state.scenario = "cancel-setup";
        const earlyAbort = new AbortController();
        const setup = assert.rejects(Promise.resolve(model.doStream({ ...options, abortSignal: earlyAbort.signal })));
        for (let i = 0; i < 100 && !fake.state.release; i++) await delay(10);
        assert.ok(fake.state.release, "native request is waiting before response headers");
        earlyAbort.abort();
        await setup;
        for (let i = 0; i < 100 && !fake.state.canceled; i++) await delay(10);
        assert.equal(fake.state.canceled, true);
        checkCounts(++nativeCount, 2);

        fake.state.canceled = false;
        fake.state.scenario = "hold";
        const held = (await model.doStream(options)).stream.getReader();
        for (;;) {
          const part = await held.read();
          assert.equal(part.done, false);
          if (part.value?.type === "text-delta") break;
        }
        assert.ok(fake.state.release, "the native stream is still open after the client received a delta");
        fake.state.release();
        while (!(await held.read()).done) { /* drain */ }
        fake.state.scenario = "late";
        const committed = await collect((await model.doStream(options)).stream);
        assert.ok(committed.some(part => part.type === "text-delta"));
        assert.ok(committed.some(part => part.type === "error"));
        fake.state.scenario = "tool-then-fail";
        const toolParts = await collect((await model.doStream({ ...options, tools: [tool] })).stream);
        assert.ok(toolParts.some(part => part.type === "tool-call"));
        assert.ok(toolParts.some(part => part.type === "error"));
        nativeCount += 3; // Held success, text then error, and tool then error.
        checkCounts(nativeCount, 2);
        fake.state.scenario = "long";
        const large = await collect((await model.doStream(options)).stream);
        assert.equal(large.filter(part => part.type === "text-delta").reduce((len, part) => len + part.delta.length, 0), (17 << 20) + "bedrock ok".length);
        assert.equal(large.at(-1)?.type, "finish");
        fake.state.scenario = "oversized-frame";
        const invalid = await collect((await model.doStream(options)).stream);
        assert.equal(invalid.at(-1)?.type, "error");
        assert.match(JSON.stringify(invalid.at(-1)), /frame length .* exceeds limit/);
        nativeCount += 2;
        checkCounts(nativeCount, 2);
        fake.state.scenario = "cancel";
        const abort = new AbortController();
        const canceled = (await model.doStream({ ...options, abortSignal: abort.signal })).stream.getReader();
        for (;;) {
          const part = await canceled.read();
          assert.equal(part.done, false);
          if (part.value?.type === "text-delta") break;
        }
        abort.abort();
        await canceled.cancel().catch(() => {});
        for (let i = 0; i < 100 && !fake.state.canceled; i++) await delay(10);
        assert.equal(fake.state.canceled, true);
        checkCounts(++nativeCount, 2);
      } finally { await close(); }
    });

    it("projects clean Bedrock cutoffs as native upstream failures and ProviderWire interruptions", async () => {
      const { host, fake, fallback, close } = await harness.start();
      try {
        for (const scenario of ["cut-open", "cut-closed", "cut-frame"]) {
          fake.state.scenario = scenario;
          const corrupt = scenario === "cut-frame";
          const wire = await collect((await client(host)("primary-alias").doStream(options)).stream);
          assert.ok(wire.some(part => part.type === "text-delta" && part.delta === "bedrock ok"));
          assert.equal(wire.some(part => part.type === "text-end"), scenario === "cut-closed");
          assert.equal(wire.some(part => part.type === "error"), corrupt);
          const last = wire.at(-1);
          if (corrupt) {
            assert.equal(last?.type, "error");
            assert.match(JSON.stringify(last), /unexpected EOF/);
          } else {
            assert.equal(last?.type, "finish");
            assert.deepEqual(last.finishReason, { unified: "interrupted" });
          }

          for (const route of ["chat/completions", "messages", "responses"]) {
            const input = route === "responses"
              ? { input: "hi", store: false, max_output_tokens: 64 }
              : {
                  messages: [{ role: "user", content: "hi" }],
                  ...(route === "messages" ? { max_tokens: 64 } : { max_completion_tokens: 64 }),
                };
            const response = await fetch(`${host.baseURL}/v1/${route}`, {
              method: "POST", headers,
              body: JSON.stringify({ model: "primary-alias", stream: true, ...input }),
              signal: AbortSignal.timeout(10_000),
            }).catch(cause => {
              throw new Error(`${scenario} on ${route} did not return headers (${fake.requests.length} native requests)`, { cause });
            });
            const body = await response.text().catch(cause => {
              throw new Error(`${scenario} on ${route} returned HTTP ${response.status} but did not finish (${fake.requests.length} native requests)`, { cause });
            });
            assert.equal(response.status, 200, body);
            assert.match(body, /bedrock ok/);
            const events = ssePayloads(body);
            if (route === "responses") {
              const terminal = events.filter(event => ["response.failed", "response.completed", "response.incomplete"].includes(event.type));
              assert.equal(terminal.length, 1, body);
              assert.equal(terminal[0].type, "response.failed");
              assert.equal(terminal[0].response.error.code, "upstream_error");
              assert.ok(events.some(event => event.type === "response.output_text.delta" && event.delta === "bedrock ok"));
              continue;
            }
            const errors = events.filter(part => part.error).map(part => part.error);
            assert.equal(errors.length, 1, body);
            if (route === "messages") {
              assert.equal(errors[0].message, corrupt ? "internal error" : "upstream failure");
              assert.doesNotMatch(body, /event: message_(?:delta|stop)/);
            } else {
              assert.equal(errors[0].code, corrupt ? "internal_error" : "upstream_error");
              assert.doesNotMatch(body, /\[DONE\]|"finish_reason":"[^"]+"/);
            }
          }
        }
        assert.equal(fake.requests.length, 12);
        assert.equal(fallback.requests.length, 0);
      } finally { await close(); }
    });

    it("serves mapped functions, tool history, and usage over both compatibility routes", async () => {
      const { host, fake, fallback, close } = await harness.start();
      try {
        fake.state.scenario = "tool";
        fallback.failureStatus = 503;
        const chat = {
          model: "bedrock-second",
          max_completion_tokens: 64,
          parallel_tool_calls: false,
          messages: [
            { role: "user", content: "weather?" },
            { role: "assistant", tool_calls: [{ id: "prior-call", type: "function", function: { name: "weather", arguments: '{"city":"Rio"}' } }] },
            { role: "tool", tool_call_id: "prior-call", content: "sunny" },
          ],
          tools: [{ type: "function", function: { name: "weather", parameters: tool.inputSchema } }],
          tool_choice: { type: "function", function: { name: "weather" } },
        };
        const messages = {
          model: "assistant", max_tokens: 64,
          messages: [
            { role: "user", content: "weather?" },
            { role: "assistant", content: [{ type: "tool_use", id: "prior-call", name: "weather", input: { city: "Rio" } }] },
            { role: "user", content: [{ type: "tool_result", tool_use_id: "prior-call", content: "sunny" }] },
          ],
          tools: [{ name: "weather", input_schema: tool.inputSchema }],
          tool_choice: { type: "tool", name: "weather", disable_parallel_tool_use: true },
          output_config: { effort: "high" },
        };
        for (const [route, payload] of [["chat/completions", chat], ["messages", messages]] as const) {
          for (const stream of [false, true]) {
            const response = await fetch(`${host.baseURL}/v1/${route}`, {
              method: "POST", headers,
              body: JSON.stringify({ ...payload, stream, ...(route === "chat/completions" && stream ? { stream_options: { include_usage: true } } : {}) }),
              signal: AbortSignal.timeout(10_000),
            });
            const rendered = await response.text();
            assert.equal(response.status, 200, rendered);
            assert.match(rendered, /bedrock-tool-1/);
            assert.match(rendered, /Oslo/);
            assert.match(rendered, route === "messages" ? /"output_tokens":4/ : /"completion_tokens":4/);
            assert.match(rendered, route === "messages" ? /"stop_reason":"tool_use"/ : /"finish_reason":"tool_calls"/);
            const native = fake.requests.at(-1);
            assert.ok(native);
            assert.match(JSON.stringify(native.body.messages), /"toolResult":\{"toolUseId":"prior-call"/);
            assert.match(JSON.stringify(native.body.messages), /sunny/);
            assert.equal(native.body.toolConfig.tools[0].toolSpec.name, "weather");
            assert.equal(native.body.additionalModelRequestFields.tool_choice.disable_parallel_tool_use, true);
            assert.equal(native.body.inferenceConfig.maxTokens, 64);
            assert.doesNotMatch(JSON.stringify(native.body), /"store"|"anthropic_version"|"effort"|"strictJsonSchema"|"max_tokens"|"max_completion_tokens"/);
          }
        }
        assert.equal(fallback.requests.length, 2);
        assert.equal(fake.requests.length, 4);
      } finally { await close(); }
    });

    it("preserves helpful failure diagnostics and masks credential echoes with capture off or on", async () => {
      const observer = await harness.observe();
      const observed: unknown[][] = [];
      const signatures = new Set<string>();
      try {
        for (const capture of [false, true]) {
          const args = capture ? ["--agento11y.enabled", "--agento11y.protocol=http", `--agento11y.endpoint=${observer.url}`, "--no-agento11y.tls"] : [];
          const { host, fake, close } = await harness.start(args, { GF_PLUGIN_AGENTO11Y_TOKEN: "integration-agento11y-key" });
          try {
            const seen: unknown[] = [];
            for (const scenario of ["helpful", "echo"]) {
              fake.state.scenario = scenario;
              for (const streaming of [false, true]) {
                const response = await request(host, "assistant", streaming, { ...options, includeRawChunks: true });
                const body = await response.text();
                const document = streaming ? ssePayloads(body).find(part => part.error?.data?.nativeError) : JSON.parse(body);
                assert.ok(document);
                const native = streaming ? document.error.data.nativeError : document.providerMetadata.gateway.execution.attempts[0].error;
                assert.deepEqual(native, {
                  message: scenario === "echo" ? "Capacity is busy: [REDACTED] [REDACTED] [REDACTED] [REDACTED]" : "Capacity is busy",
                  type: "ServiceUnavailableException", code: "capacity", statusCode: 503,
                });
                if (streaming) {
                  assert.equal(document.error.statusCode, 503);
                  assert.equal(document.error.retryable, true);
                } else {
                  assert.equal(response.status, 503);
                }
                const nativeSig = String(fake.requests.at(-1)?.headers.authorization).split("Signature=")[1];
                assert.ok(nativeSig);
                signatures.add(nativeSig);
                for (const secret of [bedrockTestCredentials.AWS_ACCESS_KEY_ID, bedrockTestCredentials.AWS_SECRET_ACCESS_KEY, bedrockTestCredentials.AWS_SESSION_TOKEN, nativeSig]) {
                  assert.equal(body.includes(secret), false);
                  assert.equal((host.stderr + await host.metrics()).includes(secret), false);
                }
                seen.push(body.replace(/"timestamp":"[^"]+"/g, '"timestamp":"fixed"'));
              }
            }
            observed.push(seen);
          } finally { await close(); }
        }
        assert.deepEqual(observed[0], observed[1]);
        await observer.waitForGenerations(4);
        assert.equal(observer.generations.length, 4);
        for (const generation of observer.generations) {
          assert.deepEqual(generation.model, { provider: "grafana", name: "balanced" });
          assert.equal(typeof (generation.metadata as Record<string, unknown>)["gateway.correlation_id"], "string");
        }
        assert.ok(observer.generations.filter(generation => generation.call_error === "server_error").length >= 2, "both unary native failures are exported as errors");
        const exported = JSON.stringify(observer.generations);
        assert.doesNotMatch(exported, /bedrock question|dummy-bedrock|DUMMYBEDROCK|Capacity is busy/);
        for (const signature of signatures) assert.ok(!exported.includes(signature));
      } finally { await observer.stop(); }
    });
  });
}
