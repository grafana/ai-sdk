import assert from "node:assert/strict";
import { Readable } from "node:stream";
import { test } from "node:test";
import { agentContainerArgs } from "./gateway-agent-capture.mts";
import { readFrames, type AgentRun } from "./gateway-agent-profiles.mts";
import { createAgentRecorder } from "./gateway-agent-recording.mts";
import { agentResponseProjection, checkAgentReplay } from "./gateway-agent-replay.mts";
import { listenLocal, readBytes } from "./inbound-record-transport.mts";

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
  ] as const) await assert.rejects(start().forward(frame), error);
  assert.equal(uploads, 0);
  const recorder = start();
  await assert.rejects(recorder.forward(call), /sensitive-content screening/);
  assert.equal(uploads, 1);
  assert.throws(() => recorder.finish(), /complete admitted/);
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
  assert.deepEqual(agentResponseProjection("chat", observed.bytes, "sse", 200), { text: "", reasoning: "why",
    reasoningDetails: [{ text: "why" }], tools: [], finish: "stop", usage: { cost: 0, is_byok: false } });
});

test("a pinned agent failure requires the exact difference and clean replay integrity", () => {
  const cases = [{ name: "reasoning-continuation", exchange: 1, expectedFailure: { issues: [1306], differences: ["status:200->400", "native-count:1->0"] } }];
  const observed = { exchange: 1, status: 400, count: 0, differences: [...cases[0].expectedFailure.differences], replayErrors: [] };
  assert.deepEqual(checkAgentReplay(cases, [observed]), []);
  assert.match(checkAgentReplay(cases, [])[0], /count/);
  assert.match(checkAgentReplay(cases, [{ ...observed, differences: [] }])[0], /observed no differences/);
  assert.match(checkAgentReplay(cases, [{ ...observed, differences: ["status:200->403"] }])[0], /observed status:200->403/);
  assert.match(checkAgentReplay(cases, [{ ...observed, replayErrors: ["extra request"] }])[0], /integrity failed/);
});
