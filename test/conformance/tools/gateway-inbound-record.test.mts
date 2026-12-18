import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, type TestContext } from "node:test";
import { EventStreamCodec } from "@smithy/eventstream-codec";
import { replayBedrockFixture } from "./bedrock-framing.mts";
import { bedrockReplayCredentials, checkBedrockRequest } from "./gateway-native-replay.mts";
import { prepareInboundRecording, runInboundRecording } from "./inbound-record.mts";
import { listenLocal, screenExchange, startTap, withRecordingEndpoint } from "./inbound-record-transport.mts";
import { loadRecordingCases, screenPublic, transportFailure } from "./inbound-record-case.mts";
import { continueRequest, observeSDK } from "./inbound-record-sdk.mts";

const limits = { maxOutputTokens: 2048, maxRequestBytes: 65_536, estimatedUSD: 0.01 };
const env = { OPENAI_API_KEY: "dummy-openai-recorder-secret", ANTHROPIC_API_KEY: "dummy-anthropic-recorder-secret" };
const messages = [{ role: "user", content: "Return the result." }];
const schema = { type: "object", properties: { value: { type: "string" } }, required: ["value"], additionalProperties: false };
const image = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg==";
const message = { type: "message", id: "msg_fixture", role: "assistant", model: "claude-fixture", content: [{ type: "text", text: "Done" }],
  stop_reason: "end_turn", stop_sequence: null, usage: { input_tokens: 4, output_tokens: 2 } };

function output(t: TestContext) {
  const dir = mkdtempSync(join(tmpdir(), "inbound-record-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return join(dir, "capture");
}

function fake(t: TestContext, reply: (path: string, body: any, headers: import("node:http").IncomingHttpHeaders, bytes: string) => { body: string | Buffer; status?: number; media?: string; encoding?: string; delayedEOF?: boolean }) {
  const requests: { path: string; body: any; bytes: string }[] = [];
  const back = listenLocal((req, res) => {
    req.setEncoding("utf8");
    let bytes = "";
    req.on("data", chunk => { bytes += chunk; });
    req.on("end", () => {
      try {
        const path = req.url!;
        const body = path === "/token" ? Object.fromEntries(new URLSearchParams(bytes)) : JSON.parse(bytes);
        requests.push({ path, body, bytes });
        const wire = reply(path, body, req.headers, bytes);
        res.writeHead(wire.status ?? 200, { "content-type": wire.media ?? "application/json", "x-request-id": "fixture-request", "set-cookie": "not-evidence=1",
          ...(wire.encoding ? { "content-encoding": wire.encoding } : {}) });
        if (wire.delayedEOF) {
          res.write(wire.body);
          setTimeout(() => res.end(), 25);
        } else res.end(wire.body);
      } catch (error) { res.destroy(error as Error); }
    });
  });
  t.after(async () => (await back).close());
  return back.then(({ origin }) => ({ url: new URL(origin), requests }));
}

const sse = <T extends { type: string }>(events: T[]) => events.map(event => `event: ${event.type}\r\ndata: ${JSON.stringify(event)}\r\n\r\n`).join("");
const chatWire = [{ delta: { role: "assistant", tool_calls: [{ index: 0, id: "call_chat_fixture", type: "function", function: { name: "lookup", arguments: '{"value":"a"}' } }] }, finish_reason: null },
  { delta: {}, finish_reason: "tool_calls" }].map(choice => `data: ${JSON.stringify({ object: "chat.completion.chunk", id: "chat_fixture", model: "chat-fixture", created: 1, choices: [{ ...choice, index: 0 }] })}\r\n\r\n`).join("") + "data: [DONE]\r\n\r\n";
const thinking = [
  { type: "message_start", message: { ...message, stop_reason: null, content: [] } },
  { type: "content_block_start", index: 0, content_block: { type: "thinking", thinking: "", signature: "" } },
  { type: "content_block_delta", index: 0, delta: { type: "thinking_delta", thinking: "Thought" } },
  { type: "content_block_delta", index: 0, delta: { type: "signature_delta", signature: "fixture-signature" } },
  { type: "content_block_stop", index: 0 },
  { type: "content_block_start", index: 1, content_block: { type: "tool_use", id: "toolu_fixture", name: "lookup", input: {} } },
  { type: "content_block_delta", index: 1, delta: { type: "input_json_delta", partial_json: '{"value":"a"}' } },
  { type: "content_block_stop", index: 1 },
  { type: "message_delta", delta: { stop_reason: "tool_use", stop_sequence: null }, usage: { output_tokens: 2 } },
  { type: "message_stop" },
];
const reasoning = { type: "reasoning", id: "rs_fixture", encrypted_content: "fixture-encrypted-reasoning", summary: [] };
const response = { id: "resp_fixture", object: "response", model: "responses-fixture", status: "completed", output: [reasoning,
  { type: "function_call", id: "fc_fixture", call_id: "call_responses_fixture", name: "lookup", arguments: '{"value":"a"}', status: "completed" }] };
const next = { toolResults: [{ name: "lookup", output: { value: "found" } }], options: { stream: false } };

const chat = { name: "chat", mode: "direct", api: "chat", backend: { provider: "openai", model: "chat-fixture" }, limits,
  turns: [{ request: { model: "chat-fixture", stream: true, messages, max_tokens: 64, store: false,
    tools: [{ type: "function", function: { name: "lookup", parameters: schema } }] } },
  { ...next, options: { ...next.options, response_format: { type: "json_schema", json_schema: { name: "result", schema, strict: true } } } }] };
const anthropic = { name: "messages", mode: "direct", api: "messages", backend: { provider: "anthropic", model: "claude-fixture" }, limits,
  turns: [{ request: { model: "claude-fixture", stream: true, max_tokens: 2048, thinking: { type: "enabled", budget_tokens: 1024 },
    betas: ["structured-outputs-2025-11-13"],
    system: [{ type: "text", text: "Use local data", cache_control: { type: "ephemeral" } }],
    messages: [{ role: "user", content: [{ type: "image", source: { type: "base64", media_type: "image/png", data: image } }] }],
    tools: [{ name: "lookup", input_schema: schema }] } }, next] as const };
const responses = { name: "responses", mode: "direct", api: "responses", backend: { provider: "openai", model: "responses-fixture" }, limits,
  turns: [{ request: { model: "responses-fixture", input: "Find the local value", max_output_tokens: 64, store: false, stream: true,
    include: ["reasoning.encrypted_content"], tools: [{ type: "function", name: "lookup", parameters: schema }] } }, { ...next, options: { stream: true } }] };
const rejected = { name: "bad-model", mode: "direct", api: "responses", backend: { provider: "openai", model: "missing-fixture" }, limits,
  turns: [{ request: { model: "missing-fixture", input: "Test unknown model", max_output_tokens: 64, store: false }, expect: { nativeStatus: 404, clientStatus: 404 } }] };

test("one approved run records Chat, Messages, Responses continuations and an HTTP error", async t => {
  const terminal = { ...response, status: "incomplete", incomplete_details: { reason: "max_output_tokens" }, output: [] };
  const incomplete = sse([{ type: "response.created", sequence_number: 0, response: { ...terminal, status: "in_progress" } },
    { type: "response.incomplete", sequence_number: 1, response: terminal }]);
  const initialResponse = { ...response, status: "in_progress", output: [] };
  const continuation = sse([{ type: "response.created", response: initialResponse }, ...response.output.flatMap((item, output_index) => [
    { type: "response.output_item.added", item, output_index }, { type: "response.output_item.done", item, output_index },
  ]), { type: "response.completed", response: { ...response, output: undefined } }].map((event, sequence_number) => ({ ...event, sequence_number })));
  const streamError = 'data: {"error":{"type":"invalid_request_error","message":"Fixture stream error"}}\n\ndata: [DONE]\n\n';
  const failingStream = { ...chat, name: "stream-error", backend: { ...chat.backend, model: "chat-error" },
    turns: [{ request: { model: "chat-error", store: false, max_tokens: 64, messages, stream: true }, expect: { streamError: true } }] };
  const failed = sse([{ type: "response.created", sequence_number: 0, response: initialResponse }, { type: "response.failed", sequence_number: 1,
    response: { ...initialResponse, status: "failed", error: { code: "server_error", message: "Fixture failure" } } }]);
  const failingResponse = { ...failingStream, name: "failed-response", api: "responses", backend: responses.backend,
    turns: [{ request: { ...responses.turns[0].request, input: "Return a failed response" }, expect: { streamError: true } }] };
  const untypedResponse = { ...failingResponse, name: "untyped-response-error", turns: [{ request: { ...responses.turns[0].request,
    input: "Return an SSE error" }, expect: { streamError: true } }] };
  const fakeBackend = await fake(t, (path, body, headers) => {
    if (path === "/v1/messages") {
      assert.equal(headers["x-api-key"], env.ANTHROPIC_API_KEY);
      assert.equal(headers["anthropic-version"], "2026-10-21");
      assert.equal(headers["anthropic-beta"], "structured-outputs-2025-11-13");
      return body.stream ? { body: sse(thinking), media: "text/event-stream" } : { body: `  ${JSON.stringify(message)}\n` };
    }
    assert.equal(headers.authorization, `Bearer ${env.OPENAI_API_KEY}`);
    if (body.model === "missing-fixture") return { status: 404, body: '{"error":{"message":"Unknown model","code":"model_not_found"}}\n' };
    if (body.model === "chat-error") return { body: streamError, media: "text/event-stream", delayedEOF: true };
    if (path === "/v1/responses") return { body: body.input === "Return a failed response" ? failed : body.input === "Return an SSE error"
      ? streamError.split("data: [DONE]")[0] : Array.isArray(body.input) ? incomplete : continuation, media: "text/event-stream" };
    return body.stream ? { body: chatWire, media: "text/event-stream" } : { body: JSON.stringify({ id: "chat_final", object: "chat.completion", model: "chat-fixture", created: 1,
      choices: [{ index: 0, finish_reason: "stop", message: { role: "assistant", content: '{"value":"found"}' } }] }) };
  });
  const root = output(t);
  let approvals = 0;
  assert.equal(await runInboundRecording(JSON.stringify({ cases: [chat, anthropic, responses, rejected, failingStream, failingResponse, untypedResponse] }), root, async summary => {
    approvals++;
    assert.match(summary, /responses-fixture.*2 turn\(s\).*2048 output tokens.*0.01 USD/);
    assert.equal(fakeBackend.requests.length, 0);
    return true;
  }, { env, localTargets: { "api.openai.com": fakeBackend.url, "api.anthropic.com": fakeBackend.url } }), true);
  assert.equal(approvals, 1);
  const [chat1, chat2, messages1, messages2, responses1, responses2, error] = fakeBackend.requests;
  assert.deepEqual(chat2.body.messages.at(-1), { role: "tool", tool_call_id: "call_chat_fixture", content: '{"value":"found"}' });
  const chatResult = JSON.parse(readFileSync(join(root, "chat", "recorded-sdk.json"), "utf8"))[0].result;
  assert.equal(chat2.body.messages.at(-2).refusal, null);
  const projected = continueRequest(chat.turns[0].request!, chatResult,
    { ...next, chatAssistantHistory: "agent" });
  assert.deepEqual(Object.keys((projected.messages as Record<string, unknown>[]).at(-2)!).sort(), ["content", "role", "tool_calls"]);
  assert.deepEqual(chat2.body.response_format.json_schema.schema, schema);
  assert.deepEqual(messages1.body.system, anthropic.turns[0].request?.system);
  assert.equal(messages1.body.messages[0].content[0].source.data, image);
  assert.deepEqual(messages2.body.messages[1].content[0], { type: "thinking", thinking: "Thought", signature: "fixture-signature" });
  assert.equal(messages2.body.messages[2].content[0].tool_use_id, "toolu_fixture");
  assert.deepEqual(responses2.body.input[1], reasoning);
  assert.equal(responses2.body.input.at(-1).call_id, "call_responses_fixture");
  const read = (name: string, file: string) => readFileSync(join(root, name, file), "utf8");
  assert.equal(read("chat", "input-1.sse"), chatWire);
  assert.equal(read("messages", "input-2.json"), `  ${JSON.stringify(message)}\n`);
  assert.equal(read("responses", "input-2.sse"), incomplete);
  assert.equal(JSON.parse(read("responses", "recorded-sdk.json"))[1].result.status, "incomplete");
  assert.deepEqual(JSON.parse(read("bad-model", "recording.json")).http, [{ status: 404, headers: { "content-type": "application/json", "x-request-id": "fixture-request" } }]);
  assert.equal(read("stream-error", "input-1.sse"), streamError);
  assert.equal(JSON.parse(read("stream-error", "recorded-sdk.json"))[0].error.body.type, "invalid_request_error");
  assert.equal(JSON.parse(read("failed-response", "recorded-sdk.json"))[0].result.status, "failed");
  assert.equal(JSON.parse(read("untyped-response-error", "recorded-sdk.json"))[0].error.body.type, "invalid_request_error");
  for (const [c, sent] of [[chat, chat1], [anthropic, messages1], [responses, responses1], [rejected, error]] as const) {
    const stored = read(c.name, "recorded-requests.jsonl");
    assert.equal(JSON.parse(stored.split("\n")[0]).body, sent.bytes);
    for (const file of readdirSync(join(root, c.name))) assert.doesNotMatch(read(c.name, file), /dummy-.*-recorder-secret|set-cookie/);
  }
});

test("recording fails closed before egress and before publishing any case", async t => {
  const root = output(t);
  let reply = {};
  const fakeBackend = await fake(t, () => ({ body: JSON.stringify(reply) }));
  const settings = { env, localTargets: { "api.anthropic.com": fakeBackend.url, "api.openai.com": fakeBackend.url } };
  const request = { model: "claude-fixture", messages, max_tokens: 32 };
  const c = { ...anthropic, turns: [{ request }] };
  const run = (cases: unknown[], approve: () => Promise<boolean>) => runInboundRecording(JSON.stringify({ cases }), root, approve, settings);
  await assert.rejects(run([{ ...c, turns: [{ request: { ...request, max_tokens: 4096 } }] }], async () => assert.fail("approval requested")), /token limit/);
  await assert.rejects(run([{ ...c, turns: [{ request: { ...request, messages: [{ role: "user", content: [{ type: "image", source: { type: "url", url: "https://example.invalid/image" } }] }] } }] }],
    async () => assert.fail("approval requested")), /inline image/);
  for (const [base, fields] of [[chat, { web_search_options: {} }], [responses, { prompt: { id: "stored" } }],
    [responses, { input: [{ type: "additional_tools", tools: [{ type: "mcp", server_url: "https://example.invalid" }] }] }],
    [responses, { input: [{ type: "tool_search_output", tools: [{ type: "file_search", vector_store_ids: ["stored"] }] }] }],
    [anthropic, { container: "stored" }], [anthropic, { thread: "stored" }]] as const) {
    await assert.rejects(run([{ ...base, turns: [{ request: { ...base.turns[0].request, ...fields } }] }], async () => assert.fail("approval requested")), /stateless|stored items/);
  }
  assert.equal(await run([c], async () => false), false);
  await assert.rejects(run([c, { ...c, name: env.ANTHROPIC_API_KEY }], async () => assert.fail("credential reached approval")), /sensitive/);
  assert.equal(fakeBackend.requests.length, 0);
  await assert.rejects(run([c], async () => true), /incomplete native or SDK result/);
  reply = { ...message, content: [{ type: "text", text: env.ANTHROPIC_API_KEY }] };
  await assert.rejects(run([c], async () => true), /sensitive/);
  reply = { id: "chunk-wrong", object: "chat.completion.chunk", choices: [{ message: { role: "assistant", content: "Text" }, finish_reason: "stop" }] };
  await assert.rejects(run([{ ...chat, turns: [{ request: { ...chat.turns[0].request, stream: false } }] }], async () => true), /incomplete native or SDK result/);
  assert.equal(fakeBackend.requests.length, 3);
  assert.deepEqual(readdirSync(join(root, "..")), []);
});

test("transport diagnostics keep only safe connection causes", async t => {
  const backend = await listenLocal((_req, res) => res.destroy());
  t.after(backend.close);
  const request = { model: "claude-fixture", messages, max_tokens: 32 };
  await assert.rejects(observeSDK("messages", backend.origin, "", "dummy-sdk-key", request, AbortSignal.timeout(5_000)),
    { message: "official SDK transport failed (UND_ERR_SOCKET)" });
  const root = output(t);
  const raw = JSON.stringify({ cases: [{ ...anthropic, turns: [{ request }] }] });
  await assert.rejects(runInboundRecording(raw, root, async () => true,
    { env, localTargets: { "api.anthropic.com": new URL(backend.origin) } }), { message: "messages turn 1: native HTTP transport failed (ECONNRESET)" });
  assert.deepEqual(readdirSync(join(root, "..")), []);
  const unsafe = Object.assign(new Error("https://private.invalid/ Authorization: dummy-key"), { name: "RawBody", code: "DUMMY_KEY" });
  assert.equal(transportFailure("native HTTP", unsafe).message, "native HTTP transport failed (Error)");
  const close = async () => { throw unsafe; };
  const sdkFailure = transportFailure("official SDK", unsafe, "APIConnectionError");
  await assert.rejects(withRecordingEndpoint(close, async () => { throw sdkFailure; }), error => error === sdkFailure);
  await assert.rejects(withRecordingEndpoint(close, async () => null), { message: "local recording transport did not close cleanly" });
  const [c] = loadRecordingCases(raw);
  const tap = startTap(c, new URL(backend.origin), "dummy", { key: "dummy", env: {} }, new Set(), AbortSignal.timeout(5_000));
  tap.begin(request, 200, false);
  assert.throws(() => tap.finish(undefined, 400), /SDK HTTP 400/);
});

test("screening diagnoses the stage, detector and safe field path without exempting opaque items", () => {
  const fixture = join(import.meta.dirname, "..", "openai", "upstream", "reasoning-encrypted-content", "input.chunks.txt");
  const events = readFileSync(fixture, "utf8").trimEnd().split("\n").map(line => JSON.parse(line));
  const reasoning = events.find(event => event.type === "response.output_item.done" && event.item?.type === "reasoning")?.item;
  assert.ok(reasoning?.encrypted_content);
  const input = [{ role: "user", content: "Use the local tool" }, reasoning];
  assert.doesNotThrow(() => screenPublic({ body: JSON.stringify({ input }) }, new Set(), "request"));
  const credential = "sk-" + "x".repeat(32);
  assert.throws(() => screenPublic({ input: [input[0], { ...reasoning, encrypted_content: credential }] }, new Set(), "request"),
    { message: "recording failed sensitive-content screening (request, openai-key, $.input[1].encrypted_content)" });
  assert.throws(() => screenPublic({ result: { content: [{ signature: "local-test-credential" }] } }, new Set(["local-test-credential"]), "SDK observation"),
    { message: "recording failed sensitive-content screening (SDK observation, configured-secret, $.result.content[0].signature)" });
  assert.throws(() => screenPublic({ "fixture@example.invalid": "x" }, new Set(), "response"),
    { message: "recording failed sensitive-content screening (response, email, $.*)" });
  assert.throws(() => screenPublic({ signature: "opaque" }, new Set(["signature"]), "response"),
    { message: "recording failed sensitive-content screening (response, configured-secret, $.*)" });
});

test("publication retains the SDK observation nesting limit", async t => {
  const root = output(t);
  let deep: unknown = "leaf";
  for (let i = 0; i < 60; i++) deep = { child: deep };
  const backend = await fake(t, () => ({ body: JSON.stringify({ ...message, deep }) }));
  const request = { model: "claude-fixture", messages, max_tokens: 32 };
  const raw = JSON.stringify({ cases: [{ ...anthropic, turns: [{ request }] }] });
  await assert.rejects(runInboundRecording(raw, root, async () => true, { env, localTargets: { "api.anthropic.com": backend.url } }),
    /SDK observation, depth-limit, \$\.observations\[0\]\.result/);
  assert.equal(backend.requests.length, 1);
  assert.deepEqual(readdirSync(join(root, "..")), []);
});

test("native HTTP mismatch diagnostics report only the approved and safe observed facts", async t => {
  const request = { model: "claude-fixture", messages, max_tokens: 32, stream: true };
  const raw = JSON.stringify({ cases: [{ ...anthropic, turns: [{ request }] }] });
  const unknownSecret = "ghp_" + "x".repeat(36);
  const scenarios = [
    { reply: { status: 400, media: "application/json; charset=utf-8", body: JSON.stringify({ error: {
      type: "invalid_request_error", code: "unsupported_value", message: `private URL https://example.invalid and ${env.ANTHROPIC_API_KEY}`,
    } }) }, message: "status 400 (expected 200); media application/json (expected text/event-stream); encoding identity (expected identity); error type invalid_request_error, error code unsupported_value" },
    { reply: { status: 200, media: "application/json", encoding: "gzip", body: '{"error":{"type":"invalid_request_error"}}' },
      message: "status 200 (expected 200); media application/json (expected text/event-stream); encoding gzip (expected identity)" },
    { reply: { status: 400, media: "text/plain", body: JSON.stringify({ error: { type: "invalid_request_error", code: unknownSecret } }) },
      message: "status 400 (expected 200); media text/plain (expected text/event-stream); encoding identity (expected identity); error type invalid_request_error" },
    { reply: { status: 400, media: `text/${unknownSecret}`, encoding: unknownSecret, body: "not a diagnostic value" },
      message: "status 400 (expected 200); media unreported (expected text/event-stream); encoding unreported (expected identity)" },
  ];
  for (const { reply, message } of scenarios) {
    const root = output(t);
    const backend = await fake(t, () => reply);
    await assert.rejects(runInboundRecording(raw, root, async () => true, { env, localTargets: { "api.anthropic.com": backend.url } }),
      { message: `messages turn 1: native HTTP mismatch: ${message}` });
    assert.deepEqual(readdirSync(join(root, "..")), []);
  }
});

test("noninteractive approval binds the case body and the fresh output path", async t => {
  const root = output(t);
  const request = { model: "claude-fixture", messages, max_tokens: 32 };
  const plan = (request: object) => JSON.stringify({ cases: [{ ...anthropic, turns: [{ request }] }] });
  const raw = plan(request);
  const approval = prepareInboundRecording(raw, root);
  assert.match(approval.digest, /^[0-9a-f]{64}$/);
  assert.ok(approval.summary.includes(`Output: ${approval.root}\nPlan SHA-256: ${approval.digest}`));
  const noCredentials = new Proxy({}, { get() { return assert.fail("credential accessed before approval matched"); } });
  for (const [candidate, destination] of [[plan({ ...request, system: "A changed prompt." }), root], [raw, join(root, "..", "different")]]) {
    await assert.rejects(runInboundRecording(candidate, destination, async () => assert.fail("wrong plan reached approval"),
      { env: noCredentials }, approval.digest), /does not match the screened plan/);
  }
  const backend = await fake(t, () => ({ body: JSON.stringify(message) }));
  assert.equal(await runInboundRecording(raw, root, async summary => {
    assert.equal(summary, approval.summary);
    assert.equal(backend.requests.length, 0);
    return true;
  }, { env, localTargets: { "api.anthropic.com": backend.url } }, approval.digest), true);
  assert.equal(backend.requests.length, 1);
});

test("CLI rejects a stale digest without exposing credentials or Git overrides to the revision check", t => {
  const directory = output(t);
  mkdirSync(directory);
  const cases = join(directory, "cases.json");
  writeFileSync(cases, JSON.stringify({ cases: [rejected] }));
  writeFileSync(join(directory, "git"), '#!/bin/sh\ntest -z "$ANTHROPIC_API_KEY$GIT_DIR" || exit 9\nprintf "offline-version\\n"\n', { mode: 0o700 });
  const result = spawnSync(process.execPath, ["--import", "tsx", "record.mts", "--cases", cases, "--output", join(directory, "new"),
    "--approve-plan", "0".repeat(64)], { cwd: import.meta.dirname, encoding: "utf8", env: {
    PATH: `${directory}:${process.env.PATH}`, TMPDIR: process.env.TMPDIR, ANTHROPIC_API_KEY: "dummy-cli-secret", GIT_DIR: "wrong-dir",
  } });
  assert.ifError(result.error);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /--approve-plan does not match the screened plan/);
  assert.doesNotMatch(result.stderr, /dummy-cli-secret/);
});

test("recording refuses an output parent redirected during capture", async t => {
  const directory = output(t);
  const parent = join(directory, "parent");
  const redirect = join(directory, "redirect");
  mkdirSync(parent, { recursive: true });
  mkdirSync(redirect);
  const root = join(parent, "new");
  const raw = JSON.stringify({ cases: [{ ...anthropic, turns: [{ request: { model: "claude-fixture", messages, max_tokens: 32 } }] }] });
  const approval = prepareInboundRecording(raw, root);
  assert.throws(() => prepareInboundRecording(raw, join(parent, "new\nPlan SHA-256: forged")), /control characters/);
  const backend = await fake(t, () => {
    renameSync(parent, join(directory, "moved"));
    symlinkSync(redirect, parent, "dir");
    return { body: JSON.stringify(message) };
  });
  await assert.rejects(runInboundRecording(raw, root, async () => true,
    { env, localTargets: { "api.anthropic.com": backend.url } }, approval.digest), /output parent changed after preflight/);
  assert.equal(backend.requests.length, 1);
  assert.deepEqual(readdirSync(redirect), []);
  assert.deepEqual(readdirSync(join(directory, "moved")), []);
});

test("Gateway preflight uses the explicit absolute binary directory and rejects a stale build", t => {
  const directory = output(t);
  mkdirSync(directory);
  const cases = join(directory, "cases.json");
  const raw = JSON.stringify({ cases: [{ ...chat, mode: "gateway", backend: anthropic.backend,
    turns: [{ request: { ...chat.turns[0].request, model: "conformance" } }] }] });
  writeFileSync(cases, raw);
  writeFileSync(join(directory, "gateway"), "test-only witness");
  writeFileSync(join(directory, "go"), '#!/bin/sh\nprintf "\\tpath\\tgithub.com/grafana/ai-sdk/ai-gateway/pkg\\n\\tbuild\\t-tags=gatewaytest\\n\\tbuild\\tvcs.revision=stale\\n\\tbuild\\tvcs.modified=false\\n"\n', { mode: 0o700 });
  const destination = join(directory, "capture");
  assert.notEqual(prepareInboundRecording(raw, destination, directory).digest, prepareInboundRecording(raw, destination, join(directory, "..")).digest);
  const preflight = (bins: string) => spawnSync(process.execPath, ["--import", "tsx", "record.mts", "--cases", cases,
    "--output", destination, "--bin-dir", bins, "--preflight"], { cwd: import.meta.dirname, encoding: "utf8", env: {
    PATH: `${directory}:${process.env.PATH}`, TMPDIR: process.env.TMPDIR, GATEWAY_RECORD_BIN_DIR: "/missing-fallback",
  } });
  const relative = preflight("relative");
  const stale = preflight(directory);
  assert.ifError(relative.error);
  assert.ifError(stale.error);
  assert.equal(relative.status, 1);
  assert.equal(stale.status, 1);
  assert.match(relative.stderr, /--bin-dir must be an absolute path/);
  assert.match(stale.stderr, /rebuild gateway from the clean recording revision/);
});

test("mounted Gateway captures native requests using the verified binary snapshot", { skip: !process.env.GATEWAY_RECORD_BIN_DIR }, async t => {
  const backend = await fake(t, (path, body, headers) => {
    assert.equal(path, "/v1/messages");
    assert.equal(body.model, "claude-fixture");
    assert.equal(headers["x-api-key"], env.ANTHROPIC_API_KEY);
    return { body: JSON.stringify(message) };
  });
  const root = output(t);
  const c = { ...chat, name: "translated", mode: "gateway", backend: anthropic.backend, turns: [{ request: {
    model: "conformance", messages, max_tokens: 64, store: false,
  } }] };
  const r = { ...c, name: "translated-responses", api: "responses", turns: [{ request: {
    model: "conformance", input: "Returns through the mounted Gateway", max_output_tokens: 64, store: false,
  } }] };
  const binaries = join(root, "..", "bins");
  mkdirSync(binaries);
  for (const binary of ["gateway", "plugin-host"]) copyFileSync(join(process.env.GATEWAY_RECORD_BIN_DIR!, binary), join(binaries, binary));
  assert.equal(await runInboundRecording(JSON.stringify({ cases: [c, r] }), root, async () => {
    writeFileSync(join(binaries, "gateway"), "unverified replacement");
    return true;
  }, { env, binaries, localTargets: { "api.anthropic.com": backend.url } }), true);
  assert.equal(backend.requests.length, 2);
  assert.equal(JSON.parse(readFileSync(join(root, c.name, "recorded-requests.jsonl"), "utf8")).body, backend.requests[0].bytes);
  const [observed] = JSON.parse(readFileSync(join(root, c.name, "recorded-sdk.json"), "utf8"));
  assert.equal(JSON.parse(observed.request.body).model, "conformance");
  assert.equal(observed.result.choices[0].message.content, "Done");
});

test("direct Vertex uses the pinned SDK and excludes OAuth from captures and logs", async t => {
  const backend = { provider: "vertex", model: "claude-haiku-4-5@20251001", project: "fixture-project", location: "us-east5" };
  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const privateKeyPEM = privateKey.export({ type: "pkcs1", format: "pem" }).toString();
  const clientEmail = "vertex-fixture@example.invalid";
  const accessToken = "dummy-direct-vertex-oauth-token";
  let assertion = "";
  let echoToken = false;
  const native = await fake(t, (path, body, headers) => {
    if (path === "/token") {
      assert.equal(body.grant_type, "urn:ietf:params:oauth:grant-type:jwt-bearer");
      assert.equal(typeof body.assertion, "string");
      assertion = body.assertion;
      return { body: JSON.stringify({ access_token: accessToken, token_type: "Bearer", expires_in: 3600 }) };
    }
    assert.equal(headers.host, "us-east5-aiplatform.googleapis.com");
    assert.ok(headers.authorization === `Bearer ${accessToken}` && !headers["x-api-key"]);
    assert.equal(body.anthropic_version, "vertex-2023-10-16");
    assert.equal(body.model, undefined);
    assert.equal(decodeURIComponent(path), `/v1/projects/${backend.project}/locations/us-east5/publishers/anthropic/models/${backend.model}:${body.stream ? "streamRawPredict" : "rawPredict"}`);
    const events = echoToken ? thinking.map(event => event.delta?.type === "thinking_delta"
      ? { ...event, delta: { type: "thinking_delta", thinking: accessToken } } : event) : thinking;
    return body.stream ? { body: sse(events), media: "text/event-stream" } : { body: JSON.stringify(message) };
  });
  const logs: string[] = [];
  for (const level of ["debug", "info", "log", "warn", "error"] as const) t.mock.method(console, level, (...values: unknown[]) => { logs.push(values.map(String).join(" ")); });
  const root = output(t);
  const c = { ...anthropic, name: "direct-vertex", backend, turns: [
    { request: { ...anthropic.turns[0].request, model: backend.model } }, next,
  ] };
  const settings = {
    env: { VERTEX_SERVICE_ACCOUNT_KEY: JSON.stringify({ type: "service_account", client_email: clientEmail, private_key: privateKeyPEM }) },
    localTargets: { "us-east5-aiplatform.googleapis.com": native.url, "oauth2.googleapis.com": native.url },
  };
  const raw = JSON.stringify({ cases: [c] });
  assert.equal(await runInboundRecording(raw, root, async summary => { logs.push(summary); return true; }, settings), true);
  assert.ok(assertion.length > 0);
  assert.equal(native.requests.length, 3);
  assert.equal(native.requests.filter(request => request.path === "/token").length, 1);
  assert.equal(native.requests[2].body.messages[1].content[0].signature, "fixture-signature");
  const directory = join(root, c.name);
  const saved = readdirSync(directory).map(file => readFileSync(join(directory, file), "utf8")).join("\n");
  const metadata = JSON.parse(readFileSync(join(directory, "recording.json"), "utf8"));
  assert.deepEqual(metadata.sdk, { name: "@anthropic-ai/vertex-sdk", version: "1.2.1" });
  assert.doesNotMatch(saved, /grant_type|access_token|\/token\b/);
  const originalAssertion = assertion;
  echoToken = true;
  const blocked = output(t);
  await assert.rejects(runInboundRecording(raw, blocked, async () => true, settings), {
    message: "direct-vertex turn 1: recording failed sensitive-content screening (response, configured-secret, $.events[2].delta.thinking)",
  });
  assert.deepEqual(readdirSync(join(blocked, "..")), []);
  for (const secret of [originalAssertion, assertion, accessToken, privateKeyPEM, clientEmail]) {
    assert.ok(!saved.includes(secret) && !logs.join("\n").includes(secret), "OAuth material escaped the recorder");
  }
});

test("direct Vertex does not log OAuth material when Google Auth logging is enabled", () => {
  const child = spawnSync(process.execPath, ["--import", "tsx", "--test", "--test-name-pattern=^direct Vertex uses the pinned SDK",
    "gateway-inbound-record.test.mts"], {
    cwd: import.meta.dirname, encoding: "utf8", timeout: 15_000,
    env: { PATH: process.env.PATH, TMPDIR: process.env.TMPDIR, GOOGLE_SDK_NODE_LOGGING: "auth" },
  });
  assert.ifError(child.error);
  assert.equal(child.status, 0);
  assert.ok(child.stdout.includes("direct Vertex uses the pinned SDK and excludes OAuth from captures and logs"),
    "the child did not run the direct Vertex recorder test");
  assert.ok(!/dummy-direct-vertex-oauth-token|fixture@example\.invalid|BEGIN [A-Z ]*PRIVATE KEY|eyJ[\w-]+\.[\w-]+\.[\w-]+/.test(child.stdout + child.stderr),
    "OAuth material escaped into process output");
});

test("mounted Messages captures verified Bedrock bytes and excludes Vertex OAuth", { skip: !process.env.GATEWAY_RECORD_BIN_DIR }, async t => {
  const region = "us-east-2";
  const aws = bedrockReplayCredentials();
  const vertexToken = "dummy-oauth-recorder-secret";
  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const vertex = { provider: "vertex", model: "claude-fixture@20250929", project: "fixture-project", location: "global" };
  const frames = replayBedrockFixture(Buffer.from([
    '{"messageStart":{"role":"assistant"}}', '{"contentBlockDelta":{"contentBlockIndex":0,"delta":{"text":"Done"}}}',
    '{"contentBlockStop":{"contentBlockIndex":0}}', '{"messageStop":{"stopReason":"end_turn"}}',
    '{"metadata":{"usage":{"inputTokens":4,"outputTokens":2,"totalTokens":6},"metrics":{"latencyMs":1}}}',
  ].join("\n") + "\n"), "local Bedrock stream");
  const codec = new EventStreamCodec(bytes => Buffer.from(bytes).toString(), text => Buffer.from(text));
  const bedrockError = (kind: "error" | "exception") => Buffer.concat([frames.subarray(0, frames.readUInt32BE(0)), codec.encode({ headers: {
    ":message-type": { type: "string", value: kind }, ":exception-type": { type: "string", value: "validationException" },
  }, body: Buffer.from('{"message":"Fixture validation failure"}') })]);
  const backend = await fake(t, (path, body, headers, bytes) => {
    if (path === "/token") {
      assert.equal(body.grant_type, "urn:ietf:params:oauth:grant-type:jwt-bearer");
      return { body: JSON.stringify({ access_token: vertexToken, token_type: "Bearer", expires_in: 3600 }) };
    }
    if (headers.host?.startsWith("bedrock-runtime.")) {
      checkBedrockRequest({ method: "POST", url: path, headers }, Buffer.from(bytes), aws);
      if (body.inferenceConfig.maxTokens === 63) return { status: 400, body: JSON.stringify({ message: headers.authorization?.split("Signature=")[1] }) };
      if (body.inferenceConfig.maxTokens === 62) return { body: bedrockError("exception"), media: "application/vnd.amazon.eventstream" };
      assert.equal(body.inferenceConfig.maxTokens, 64);
      return { body: frames, media: "application/vnd.amazon.eventstream" };
    }
    assert.equal(headers.authorization, `Bearer ${vertexToken}`);
    assert.equal(path, `/v1/projects/${vertex.project}/locations/global/publishers/anthropic/models/${vertex.model}:rawPredict`);
    return { body: JSON.stringify(message) };
  });
  const root = output(t);
  const cases = [{ name: "bedrock", backend: { provider: "bedrock", region, model: "anthropic.claude-fixture-v1:0" }, stream: true },
    { name: "vertex", backend: vertex, stream: false }].map(({ name, backend, stream }) => ({
    name, backend, mode: "gateway", api: "messages", limits,
    turns: [{ request: { model: "conformance", max_tokens: 64, messages, stream } }],
  }));
  const settings = { env: { ...aws, VERTEX_SERVICE_ACCOUNT_KEY: JSON.stringify({ type: "service_account", client_email: "fixture@example.invalid",
    private_key: privateKey.export({ type: "pkcs1", format: "pem" }) }) }, binaries: process.env.GATEWAY_RECORD_BIN_DIR,
  localTargets: Object.fromEntries([`bedrock-runtime.${region}.amazonaws.com`, "oauth2.googleapis.com", "aiplatform.googleapis.com"].map(host => [host, backend.url])) };
  const exceptionCase = { ...cases[0], name: "bedrock-exception", turns: [{ request: { ...cases[0].turns[0].request, max_tokens: 62 }, expect: { streamError: true } }] };
  assert.equal(await runInboundRecording(JSON.stringify({ cases: [...cases, exceptionCase] }), root, async summary => {
    assert.match(summary, /projects\/fixture-project\/locations\/global.*oauth2\.googleapis\.com\/token/);
    return true;
  }, settings), true);
  assert.equal(backend.requests.length, 4);
  assert.deepEqual(readFileSync(join(root, "bedrock", "input-1.eventstream")), frames);
  const [bedrock] = loadRecordingCases(JSON.stringify({ cases }));
  const { http } = JSON.parse(readFileSync(join(root, "bedrock", "recording.json"), "utf8"));
  const request = JSON.parse(readFileSync(join(root, "bedrock", "recorded-requests.jsonl"), "utf8"));
  assert.deepEqual(readFileSync(join(root, "bedrock-exception", "input-1.eventstream")), bedrockError("exception"));
  assert.throws(() => screenExchange(bedrock, { http: http[0], request, framing: "eventstream", bytes: bedrockError("error") }, true, new Set()),
    /lacks the declared terminal/);
  const echo = { ...cases[0], turns: [{ request: { ...cases[0].turns[0].request, stream: false, max_tokens: 63 }, expect: { nativeStatus: 400, clientStatus: 424 } }] };
  await assert.rejects(runInboundRecording(JSON.stringify({ cases: [echo] }), join(root, "..", "echo"), async () => true, settings), /sensitive/);
  for (const c of cases) {
    for (const file of readdirSync(join(root, c.name))) {
      const bytes = readFileSync(join(root, c.name, file), "utf8");
      for (const secret of [vertexToken, aws.AWS_ACCESS_KEY_ID, aws.AWS_SECRET_ACCESS_KEY, aws.AWS_SESSION_TOKEN, "/token", "fixture@example.invalid"]) {
        assert.ok(!bytes.includes(secret), "recording must not contain authentication material");
      }
    }
  }
});
