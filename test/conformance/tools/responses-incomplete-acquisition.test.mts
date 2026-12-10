import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { appendFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import https from "node:https";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Readable, Writable } from "node:stream";
import test, { type TestContext } from "node:test";

const profile = "openai-responses";
const selector = "openai/recorded/responses-max-output-tokens";
const config = { model: "gpt-4.1-mini", prompt: "Write a numbered list of 100 different colors, one color per line. Do not summarize or stop early.", maxRetries: 0 };
const configBytes = Buffer.from(JSON.stringify(config) + "\n");
const key = "dummy-native-responses-credential";

const terminal = {
  id: "resp_test", object: "response", status: "incomplete", model: "gpt-4.1-mini-2025-04-14",
  incomplete_details: { reason: "max_output_tokens" },
  usage: { input_tokens: 30, input_tokens_details: { cached_tokens: 0 }, output_tokens: 16, output_tokens_details: { reasoning_tokens: 0 }, total_tokens: 46 },
  output: [{ type: "message", id: "msg_test", role: "assistant", status: "incomplete", content: [{ type: "output_text", text: "One two", annotations: [] }] }],
};
const item = terminal.output[0];
const start = { ...terminal, output: [], usage: null, incomplete_details: null, status: "in_progress" };
const index = { output_index: 0, item_id: item.id, content_index: 0 };
const events = [
  { type: "response.created", response: start },
  { type: "response.in_progress", response: start },
  { type: "response.output_item.added", output_index: 0, item: { ...item, status: "in_progress", content: [] } },
  { type: "response.content_part.added", ...index, part: { ...item.content[0], text: "" } },
  { type: "response.output_text.delta", ...index, delta: "One" },
  { type: "response.output_text.delta", ...index, delta: " two" },
  { type: "response.output_text.done", ...index, text: "One two" },
  { type: "response.content_part.done", ...index, part: item.content[0] },
  { type: "response.output_item.done", output_index: 0, item },
  { type: "response.incomplete", response: terminal },
].map((event, sequence_number) => ({ ...event, sequence_number }));

function sse(input: readonly ({ type: string } & Record<string, unknown>)[]) {
  return Buffer.from(input.map(value => `event: ${value.type}\r\ndata: ${JSON.stringify(value)}\r\n\r\n`).join(""));
}

function sandbox(t: TestContext) {
  const root = mkdtempSync(join(tmpdir(), "responses-acquisition-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const dir = join(root, "testdata", "inbound", selector);
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, "config.yaml"), configBytes);
  return { root, dir };
}

function blockHTTPS(t: TestContext, payload?: Buffer, options: { complete?: boolean; statusCode?: number } = {}) {
  const mock = t.mock.method(https, "request", (_req: https.RequestOptions, respond: (res: unknown) => void) => new Writable({
    write(_chunk, _encoding, done) { done(); },
    final(done) {
      if (!payload) { done(new Error("test blocked outbound")); return; }
      const statusCode = options.statusCode ?? 200;
      respond(Object.assign(Readable.from([payload]), {
        statusCode, complete: options.complete ?? true,
        headers: { "content-type": "text/event-stream", ...(statusCode === 307 ? { location: "https://invalid.example" } : {}) },
      }));
      done();
    },
  }));
  syncBuiltinESMExports();
  t.after(() => { mock.mock.restore(); syncBuiltinESMExports(); });
  return mock;
}

test("Responses profile never falls through to Chat or legacy substring recording", () => {
  const env = { ...process.env, OPENAI_API_KEY: "", CONFORMANCE_PROFILE: "" };
  delete (env as NodeJS.ProcessEnv).CONFORMANCE_PROFILE;
  for (const args of [["--profile", profile], ["--profile", profile, "--scenario", "responses-max-output-tokens"], ["--scenario", selector]]) {
    const result = spawnSync(process.execPath, ["record.mts", ...args, "--preflight"], { cwd: import.meta.dirname, env, encoding: "utf8" });
    assert.equal(result.status, 1, result.stderr);
    assert.match(result.stderr, /official Responses recording requires (one exact --scenario|--profile openai-responses)/);
  }
  for (const [args, variables] of [[[], { CONFORMANCE_PROFILE: profile }], [["--profile", profile], {}], [["--scenario", selector], {}]] as const) {
    const result = spawnSync(process.execPath, ["--import", "tsx", "generate.mts", ...args], { cwd: import.meta.dirname, env: { ...env, ...variables }, encoding: "utf8" });
    assert.equal(result.status, 1, result.stderr);
    assert.match(result.stderr, /Responses does not generate expectations/);
  }
});

test("Responses preflight admits only the fresh fixed public case and makes zero outbound requests", async t => {
  const { root, dir } = sandbox(t);
  const egress = blockHTTPS(t);
  const { recordOfficialResponses } = await import("./record.mts");
  await recordOfficialResponses(root, selector, true, undefined);
  await assert.rejects(recordOfficialResponses(root, selector, false, undefined), /OPENAI_API_KEY is absent/);
  await assert.rejects(recordOfficialResponses(root, selector + "/..", true, undefined), /one exact --scenario/);
  writeFileSync(join(dir, "config.yaml"), JSON.stringify({ ...config, prompt: "Other input" }));
  await assert.rejects(recordOfficialResponses(root, selector, true, undefined), /approved Responses config/);
  writeFileSync(join(dir, "config.yaml"), configBytes);
  writeFileSync(join(dir, "unexpected"), "nonfresh");
  await assert.rejects(recordOfficialResponses(root, selector, true, undefined), /fresh config-only/);
  assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", "unexpected"]);
  rmSync(join(dir, "unexpected"));
  rmSync(join(dir, "config.yaml"));
  writeFileSync(join(root, "other.yaml"), configBytes);
  symlinkSync(join(root, "other.yaml"), join(dir, "config.yaml"));
  await assert.rejects(recordOfficialResponses(root, selector, true, undefined), /regular paths/);
  assert.equal(egress.mock.callCount(), 0);
});

test("the Responses proxy rejects wrong origin, request and credential role before HTTPS", async t => {
  const egress = blockHTTPS(t);
  const { openAIResponses } = await import("./official-profile.mts");
  const { responsesRequest } = await import("./responses-incomplete.mts");
  const { startRecordingProxy } = await import("./record.mts");
  const proxyToken = "dummy-loopback-responses-credential";
  const request = responsesRequest();
  const setup = (approved = request) => ({ provider: openAIResponses.provider, target: openAIResponses.origin,
    official: { protocol: openAIResponses, apiKey: key, proxyToken, requests: [approved] },
    onResponse: () => assert.fail("rejected request produced evidence"), onRequest: () => assert.fail("rejected request normalized"),
  });
  const origin = "https://wrong.example";
  await assert.rejects(startRecordingProxy({ ...setup(), target: origin }), /approved provider HTTPS endpoint/);
  const wrong = setup();
  await assert.rejects(startRecordingProxy({ ...wrong, target: origin, official: { ...wrong.official,
    protocol: { ...openAIResponses, origin },
  } }), /fixed streaming HTTPS profile/);
  const headers = { authorization: `Bearer ${proxyToken}`, "content-type": "application/json" };
  for (const [suffix, approved, sent, requestHeaders] of [
    ["/v1/responses", request, { ...request, store: true }, headers],
    ["/v1/responses", { ...request, max_output_tokens: 17 }, { ...request, max_output_tokens: 17 }, headers],
    ["/v1/responses", request, request, { ...headers, authorization: "Bearer wrong-token" }],
    ["/v1/responses", request, request, { ...headers, "x-api-key": "alternate" }],
    ["/v1/chat/completions", request, request, headers],
    ["/v1/responses?extra=true", request, request, headers],
  ] as const) {
    const tap = await startRecordingProxy(setup(approved));
    try {
      const res = await fetch(`http://127.0.0.1:${tap.port}${suffix}`, { method: "POST", headers: requestHeaders, body: JSON.stringify(sent) });
      assert.equal(res.status, 400);
      await res.arrayBuffer();
    } finally { await tap.close(); }
  }
  assert.equal(egress.mock.callCount(), 0);
});

test("the SDK snapshot detects a dropped text delta even when finalResponse is repaired by the terminal", async t => {
  const { captureIncompleteResponse, checkIncompleteResponse, rawIncompleteResponse, responsesRequest } = await import("./responses-incomplete.mts");
  const { startReplayServer } = await import("./replay.mts");
  const server = await startReplayServer("openai");
  t.after(() => server.close());
  async function capture(payload: Buffer) {
    server.activate("synthetic SDK control", { unary: false, responses: [payload] });
    try { return await captureIncompleteResponse({ baseURL: `${server.url}/v1`, token: key, request: responsesRequest() }, t.signal); }
    finally { server.deactivate(); }
  }
  const good = await capture(sse(events));
  assert.deepEqual(checkIncompleteResponse(good), rawIncompleteResponse(sse(events)));
  const dropped = await capture(sse(events.filter(value => value.sequence_number !== 4)));
  assert.deepEqual(dropped.response, good.response);
  assert.notDeepEqual(dropped.snapshots, good.snapshots);
  assert.throws(() => checkIncompleteResponse(dropped), /assembled text/);

  const withoutItems = sse([...events.slice(0, 2), { ...events.at(-1)!, response: { ...terminal, output: [] } }]);
  const empty = checkIncompleteResponse(await capture(withoutItems));
  assert.deepEqual(empty, rawIncompleteResponse(withoutItems));
  assert.deepEqual(empty.response.output, []);
  assert.deepEqual(empty.snapshots, []);
});

test("synthetic transport exercises publication, byte equality, audit and direct replay without provider access", async t => {
  const { root, dir } = sandbox(t);
  const payload = sse(events);
  const egress = blockHTTPS(t, payload);
  const { recordOfficialResponses } = await import("./record.mts");
  const { loadResponsesCase, replayResponsesCase } = await import("./responses-incomplete.mts");
  await recordOfficialResponses(root, selector, false, key);
  assert.equal(egress.mock.callCount(), 1);
  const [req] = egress.mock.calls[0].arguments;
  assert.ok(typeof req === "object" && "headers" in req && "path" in req);
  assert.equal(req.hostname, "api.openai.com");
  assert.equal(req.port, 443);
  assert.equal(req.path, "/v1/responses");
  assert.equal(req.rejectUnauthorized, true);
  assert.ok((req.headers as Record<string, unknown>).authorization === `Bearer ${key}`, "wrong outbound bearer role");
  assert.deepEqual(readFileSync(join(dir, "input.sse")), payload);
  assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", "input.sse", "recorded-requests.jsonl", "recorded-sdk.json", "recording.json"]);
  for (const name of readdirSync(dir)) assert.ok(!readFileSync(join(dir, name), "utf8").includes(key));
  assert.match(readFileSync(join(dir, "recorded-requests.jsonl"), "utf8"), /"authorization":"<redacted>"/);
  const fixture = loadResponsesCase(root, "7.65.0");
  assert.deepEqual(await replayResponsesCase(fixture), fixture.observedSDK);
  const { checkFixtureEvidence } = await import("./coverage-inventory.mts");
  assert.equal(checkFixtureEvidence(root, "7.65.0").directResponsesCount, 1);
  assert.throws(() => loadResponsesCase(root, "6.49.0"), /SDK pin differs/);
  appendFileSync(join(dir, "input.sse"), "\n");
  const invalid = checkFixtureEvidence(root, "7.65.0");
  assert.equal(invalid.directResponsesCount, 0);
  assert.match(invalid.errors.join("\n"), /responses-max-output-tokens: .*live acquisition inputs did not match/);
});

test("Responses refuses malformed or semantically wrong native responses without writing evidence", async t => {
  for (const [name, payload, options] of [
    ["truncated transport with a valid terminal", sse(events), { complete: false }],
    ["missing terminal", sse(events.slice(0, -1)), {}],
    ["completed instead of incomplete", sse([...events.slice(0, -1), { ...events.at(-1)!, type: "response.completed" }]), {}],
    ["incomplete with wrong reason", sse([...events.slice(0, -1), { ...events.at(-1)!, response: { ...terminal, incomplete_details: { reason: "content_filter" } } }]), {}],
    ["incomplete with wrong status", sse([...events.slice(0, -1), { ...events.at(-1)!, response: { ...terminal, status: "completed" } }]), {}],
    ["duplicate terminal", sse([...events, { ...events.at(-1)!, sequence_number: events.length }]), {}],
    ["dropped done item", sse(events.filter(value => value.type !== "response.output_item.done")), {}],
    ["SDK notices a completed item only after missing delta was overwritten", sse(events.filter(value => value.sequence_number !== 4)), {}],
    ["secret in a native event", sse(events.map(value => ({ ...value, opaque: key }))), {}],
    ["wrong response ID", sse([...events.slice(0, -1), { ...events.at(-1)!, response: { ...terminal, id: "resp_other" } }]), {}],
    ["wrong usage total", sse([...events.slice(0, -1), { ...events.at(-1)!, response: { ...terminal, usage: { ...terminal.usage, total_tokens: 999 } } }]), {}],
    ["redirect", sse(events), { statusCode: 307 }],
  ] as const) await t.test(name, async t => {
    const { root, dir } = sandbox(t);
    const egress = blockHTTPS(t, payload, options);
    const { recordOfficialResponses } = await import("./record.mts");
    await assert.rejects(recordOfficialResponses(root, selector, false, key));
    assert.equal(egress.mock.callCount(), 1);
    assert.deepEqual(readdirSync(dir), ["config.yaml"]);
  });
});
