import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdtempSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable } from "node:stream";
import { test } from "node:test";
import { agentContainerArgs, publishAgentRecording, terminateOnAbort } from "./gateway-agent-capture.mts";
import { readFrames, type AgentRun } from "./gateway-agent-profiles.mts";
import { createAgentRecorder } from "./gateway-agent-recording.mts";
import { agentHTTPError, agentResponseProjection, checkAgentReplay, differencePaths, loadAgentCapture } from "./gateway-agent-replay.mts";
import { listenLocal, readBytes, screenHTTPBody } from "./inbound-record-transport.mts";
import { prepareRecordingOutput } from "./inbound-record.mts";

const input: AgentRun = { agent: "claude", model: "claude-main", small: "claude-small", dummy: "local-only", sha256: "0".repeat(64) };
const key = "fake-native-key-value";
const encoded = (text: string) => Buffer.from(text).toString("base64");
const call = { id: 3, method: "POST", path: "/v1/messages?beta=true", headers: { authorization: `Bearer ${input.dummy}`,
  "anthropic-version": "2023-06-01", "anthropic-beta": "test", cookie: "not-forwarded" },
body: encoded('{ "model":"claude-main", "max_tokens":32, "stream":true, "messages":[] }') };

test("agent sandbox has no network, host workspace, credential or writable mounts", () => {
  const args = agentContainerArgs(`sha256:${input.sha256}`, "capture", "/tmp/sandbox", "/tmp/bin");
  const pair = (key: string) => args[args.indexOf(key) + 1];
  assert.equal(pair("--network"), "none");
  assert.equal(pair("--cap-drop"), "ALL");
  assert.equal(pair("--security-opt"), "no-new-privileges");
  assert.equal(pair("--user"), "65532:65532");
  assert.equal(pair("--log-driver"), "none");
  assert.ok(args.includes("--read-only"));
  assert.deepEqual(args.flatMap((arg, i) => arg === "--mount" ? [args[i + 1]] : []), [
    "type=bind,src=/tmp/sandbox,dst=/opt/sandbox,readonly", "type=bind,src=/tmp/bin,dst=/opt/tools,readonly",
  ]);
  assert.throws(() => agentContainerArgs("latest", "capture", "/tmp/sandbox", "/tmp/bin"), /immutable/);
});

test("relay reads segmented frames and fails closed on incomplete or oversized data", async () => {
  const received: unknown[] = [];
  const read = (parts: string[]) => readFrames(Readable.from(parts.map(text => Buffer.from(text))), value => received.push(value));
  await read(['{"a":', '12}\n{"b":1}\n']);
  assert.deepEqual(received, [{ a: 12 }, { b: 1 }]);
  await assert.rejects(read(['{"a":12}']), /incomplete/);
  await assert.rejects(read([" ".repeat(4 * 1024 * 1024)]), /limit/);
});

test("agent capture preserves HEAD, discovery and SSE, with credentials swapped and headers screened", async t => {
  const seen: object[] = [];
  const sse = 'event: message_stop\r\ndata: {"type":"message_stop"}\r\n\r\n';
  const endpoint = await listenLocal((req, res) => { void readBytes(req, 1024).then(bytes => {
    seen.push({ method: req.method, path: req.url, body: bytes.toString(), key: req.headers["x-api-key"], cookie: req.headers.cookie });
    if (req.method === "HEAD") res.writeHead(200).end();
    else if (req.method === "GET") res.writeHead(200, { "content-type": "application/json" }).end('{"data":[]}');
    else res.writeHead(200, { "content-type": "text/event-stream", "request-id": "req-1", "set-cookie": "private" }).end(sse);
  }); });
  t.after(endpoint.close);
  const recorder = createAgentRecorder(input, key, AbortSignal.timeout(3000), new URL(endpoint.origin));
  await recorder.forward({ id: 1, method: "HEAD", path: "/api/hello", headers: {}, body: "" });
  await recorder.forward({ id: 2, method: "GET", path: "/v1/models?limit=1000", headers: {}, body: "" });
  assert.deepEqual(await recorder.forward(call), { id: 3, status: 200, headers: { "content-type": "text/event-stream", "request-id": "req-1" }, body: encoded(sse) });
  assert.deepEqual(seen, [
    { method: "HEAD", path: "/api/hello", body: "", key: undefined, cookie: undefined },
    { method: "GET", path: "/v1/models?limit=1000", body: "", key, cookie: undefined },
    { method: "POST", path: call.path, body: Buffer.from(call.body, "base64").toString(), key, cookie: undefined },
  ]);
  const exchanges = recorder.finish();
  assert.deepEqual(exchanges.map(e => e.framing), ["empty", "json", "sse"]);
  assert.ok(!JSON.stringify(exchanges).includes(key));
  assert.ok(!JSON.stringify(exchanges).includes(input.dummy));
});

test("agent capture refuses unknown targets, unexpected keys, excess tokens and unsafe response content", async t => {
  let uploads = 0;
  const endpoint = await listenLocal((req, res) => {
    uploads++;
    req.resume();
    res.writeHead(400, { "content-type": "application/json" }).end(JSON.stringify({ error: key }));
  });
  t.after(endpoint.close);
  const start = () => createAgentRecorder(input, key, AbortSignal.timeout(3000), new URL(endpoint.origin));
  for (const [frame, error] of [
    [{ ...call, path: "https://wrong.example/v1/messages" }, /outside the approved profile/],
    [{ ...call, headers: { authorization: "Bearer unknown" } }, /disposable credential/],
    [{ ...call, body: encoded('{"model":"claude-main","max_tokens":65000}') }, /output token limit/],
    [{ ...call, body: encoded('{"model":"claude-main","container":"old-context"}') }, /stateless recording boundary/],
    [{ ...call, body: encoded('{"model":"claude-main","messages":[{"role":"user","content":[{"type":"tool_addition","tools":[{"type":"web_search_20260209","name":"web_search"}]}]}]}') }, /inline tool definitions/],
    [{ ...call, body: encoded('\uFEFF{"model":"claude-main"}') }, /UTF-8 BOM/],
    [{ ...call, body: encoded(JSON.stringify({ model: "claude-main", messages: [{ content: input.dummy }] })) },
      { message: "recording failed sensitive-content screening (request, configured-secret, $.body.messages[0].content)" }],
  ] as const) await assert.rejects(start().forward(frame), error);
  assert.equal(uploads, 0);
  const recorder = start();
  await assert.rejects(recorder.forward(call), {
    message: "recording failed sensitive-content screening (response, configured-secret, $.body.error)",
  });
  assert.equal(uploads, 1);
  assert.throws(() => recorder.finish(), /complete admitted/);
});

test("agent SSE screening reports safe paths without exposing malformed data", () => {
  const screen = (data: string) => screenHTTPBody("messages", "sse", 200, Buffer.from(`data: ${data}\n\n`), false, new Set(), false);
  assert.throws(() => screen('{"type":"message_stop","text":"a@b.io"}'), {
    message: "recording failed sensitive-content screening (response, email, $.events[0].text)",
  });
  assert.throws(() => screen("a@b.io"), {
    message: "recording failed sensitive-content screening (response, email, $.body)",
  });
  assert.throws(() => screen("opaque malformed content"), {
    message: "invalid native response JSON at $.events[0]",
  });
});

test("OpenRouter title capture preserves an omitted cap, reasoning and billing without routing overrides", async t => {
  const original = '{ "model":"deepseek/deepseek-v4.1-flash", "stream":true, "messages":[] }';
  const sse = 'data: {"choices":[{"delta":{"reasoning":"why", "reasoning_details":[{"text":"why"}]},"finish_reason":"stop"}],"usage":{"cost":0,"is_byok":false}}\n\ndata: [DONE]\n\n';
  let recorded: { path: string | undefined; body: string } | undefined;
  const endpoint = await listenLocal((req, res) => { void readBytes(req, 1024).then(bytes => {
    recorded = { path: req.url, body: bytes.toString() };
    res.writeHead(200, { "content-type": "text/event-stream" }).end(sse);
  }); });
  t.after(endpoint.close);
  const recorder = createAgentRecorder({ ...input, agent: "opencode", model: "deepseek/deepseek-v4.1-flash", openRouter: true }, key,
    AbortSignal.timeout(3000), new URL(endpoint.origin));
  const title = { ...call, path: "/v1/chat/completions", body: encoded(original) };
  await assert.rejects(recorder.forward({ ...title, id: 1, body: encoded(original.replace("[]", '[], "provider": {"zdr":false}')) }), /routing policy/);
  assert.equal(recorded, undefined);
  const clean = createAgentRecorder({ ...input, agent: "opencode", model: "deepseek/deepseek-v4.1-flash", openRouter: true }, key,
    AbortSignal.timeout(3000), new URL(endpoint.origin));
  await clean.forward(title);
  assert.deepEqual(recorded, { path: "/api/v1/chat/completions", body: original });
  const [observed] = clean.finish();
  assert.equal(observed.outputTokenCap, null);
  assert.deepEqual(observed.bytes, Buffer.from(sse));
  assert.deepEqual(agentResponseProjection("chat", observed.bytes, "sse", 200), { role: undefined, text: "", reasoning: "why",
    reasoningDetails: [{ text: "why" }], tools: [], finish: "stop", usage: { cost: 0, is_byok: false } });
});

test("a pinned agent failure requires the exact difference and clean replay integrity", () => {
  const cases = [{ name: "reasoning-continuation", exchange: 1, expectedFailure: { issues: [1306], differences: ["status:200->400", "native-count:1->0"] } }];
  const observed = { exchange: 1, status: 400, count: 0, differences: [...cases[0].expectedFailure.differences], nativeMessagesHeaders: undefined,
    control: undefined, replayErrors: [] };
  assert.match(checkAgentReplay(cases, [observed])[0], /admission control/);
  assert.match(checkAgentReplay(cases, [])[0], /count/);
  assert.match(checkAgentReplay(cases, [{ ...observed, differences: [] }])[0], /observed no differences/);
  assert.match(checkAgentReplay(cases, [{ ...observed, differences: ["status:200->403"] }])[0], /observed status:200->403/);
  assert.match(checkAgentReplay(cases, [{ ...observed, replayErrors: ["extra request"] }])[0], /integrity failed/);
  const withControl = cases.map(c => ({ ...c, expectedFailure: { ...c.expectedFailure, control: "chat-reasoning-history" as const } }));
  assert.match(checkAgentReplay(withControl, [observed])[0], /admission control/);
  assert.deepEqual(checkAgentReplay(withControl, [{ ...observed, control: { status: 200, count: 1 } }]), []);
});

test("replay distinguishes removed data, wrong values and non-protocol errors", () => {
  const payload = (data: object) => Buffer.from(`data: ${JSON.stringify({ choices: [{ delta: data, finish_reason: "tool_calls" }] })}\n\ndata: [DONE]\n\n`);
  const tool = { index: 0, id: "call", type: "function", function: { name: "read", arguments: "{}" } };
  const project = (value: object) => agentResponseProjection("chat", payload(value), "sse", 200);
  const expected = project({ role: "assistant", tool_calls: [tool] });
  const removed = differencePaths(expected, project({ tool_calls: [{ ...tool, type: undefined }] }), "response");
  assert.match(removed[0], /^removed:response\.role:/);
  assert.match(removed[1], /^removed:response\.tools\.0\.type:/);
  assert.match(differencePaths(expected, project({ role: "user", tool_calls: [tool] }), "response")[0], /^changed:response\.role:/);
  assert.notDeepEqual(differencePaths({}, { eager_input_streaming: true }, "request"), differencePaths({}, { eager_input_streaming: false }, "request"));
  assert.throws(() => agentHTTPError("text/plain", Buffer.from("Invalid request")), /protocol JSON error/);
  const error = (code: string) => Buffer.from(JSON.stringify({ error: { type: "invalid_request_error", code, message: "not exposed" } }));
  assert.equal(agentHTTPError("application/json", error("invalid_request")), "http-error:invalid_request_error/invalid_request");
  assert.notEqual(agentHTTPError("application/json", error("model_not_found")), agentHTTPError("application/json", error("invalid_request")));
});

test("Chat replay compares routing across streamed provider reports", async t => {
  const project = (...providers: (string | undefined)[]) => {
    const events = providers.map(provider => `data: ${JSON.stringify({ provider, choices: [] })}\n\n`).join("");
    return agentResponseProjection("chat", Buffer.from(events + "data: [DONE]\n\n"), "sse", 200);
  };
  const expected = project("A", "A", undefined, "A");
  assert.deepEqual(expected, project(undefined, "A"));
  for (const { name, observed, difference } of [
    { name: "removal", observed: project(undefined, undefined), difference: /^removed:response\.providers:/ },
    { name: "replacement", observed: project("B", "B", "B"), difference: /^changed:response\.providers\.0:/ },
    { name: "single chunk change", observed: project("A", "A", undefined, "B"), difference: /^added:response\.providers\.1:/ },
    { name: "A to B to A", observed: project("A", "B", undefined, "A"), difference: /^added:response\.providers\.1:/ },
  ]) await t.test(name, () => {
    assert.match(differencePaths(expected, observed, "response").join("\n"), difference);
  });
  assert.match(differencePaths(project("A", "B"), project("A", "B", "A"), "response").join("\n"), /^added:response\.providers\.2:/);
});

test("Chat replay retains the provider on unary responses", () => {
  const project = (provider?: string) => agentResponseProjection("chat", Buffer.from(JSON.stringify({ choices: [], provider })), "json", 200);
  const expected = project("A");
  assert.deepEqual(expected, { choices: [], provider: "A" });
  assert.deepEqual(project(), { choices: [] });
  assert.match(differencePaths(expected, project(), "response").join("\n"), /^removed:response\.provider:/);
  assert.match(differencePaths(expected, project("B"), "response").join("\n"), /^changed:response\.provider:/);
});

test("timeout escalation closes pipes even when the attached process ignores SIGTERM", async () => {
  const child = spawn(process.execPath, ["-e", 'process.on("SIGTERM",()=>{}); process.stdout.write("ready"); setInterval(()=>{},1000)'], { stdio: ["pipe", "pipe", "pipe"] });
  const closed = once(child, "close");
  const stop = new AbortController();
  const dispose = terminateOnAbort(child, stop.signal);
  try {
    await once(child.stdout, "data");
    stop.abort();
    assert.deepEqual(await closed, [null, "SIGKILL"]);
    assert.equal(child.stdout.destroyed && child.stdin.destroyed && child.stderr.destroyed, true);
  } finally { stop.abort(); dispose(); }
});

test("canceling during checkout verification prevents publication", async t => {
  const directory = mkdtempSync(join(tmpdir(), "agent-publication-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const plan = prepareRecordingOutput(join(directory, "capture"));
  const controller = new AbortController();
  const verification = Promise.withResolvers<void>();
  const result = publishAgentRecording(plan, [{ name: "pi", files: { "agent.json": "{}" } }], controller.signal, () => verification.promise);
  controller.abort();
  verification.resolve();
  await assert.rejects(result, /aborted/);
  assert.equal(existsSync(plan.root), false);
});

test("recorded agent requests remain admissible without modifying their bytes", async t => {
  const root = join(import.meta.dirname, "../testdata/inbound/agents");
  for (const name of readdirSync(root)) await t.test(name, async t => {
    const { metadata, exchanges } = loadAgentCapture(join(root, name));
    let index = 0;
    const endpoint = await listenLocal((req, res) => {
      const item = exchanges[index++];
      void readBytes(req, 512 * 1024).then(bytes => {
        assert.equal(bytes.toString("utf8"), item.request.body);
        res.writeHead(item.http.status, item.http.headers).end(item.bytes);
      });
    });
    t.after(endpoint.close);
    const recorder = createAgentRecorder({ agent: metadata.agent, model: metadata.model, small: metadata.small, dummy: input.dummy,
      sha256: metadata.artifact.sha256, openRouter: metadata.source === "openrouter.ai" }, key, AbortSignal.timeout(3000), new URL(endpoint.origin));
    for (const [i, item] of exchanges.entries()) await recorder.forward({ ...item.request, id: i + 1, body: encoded(item.request.body),
      headers: { ...item.request.headers, authorization: `Bearer ${input.dummy}` } });
    assert.equal(recorder.finish().length, exchanges.length);
  });
});
