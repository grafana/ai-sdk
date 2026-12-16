import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import { syncBuiltinESMExports } from "node:module";
import { Server } from "node:net";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { Readable, Writable } from "node:stream";
import test, { type TestContext } from "node:test";
import { checkCompletedResponsesAcquisition, checkCompletedResponsesNative, completedResponsesCase, completedResponsesRequest, loadCompletedResponsesCase,
  replayCompletedResponsesCase, responsesRequestLimit, type CompletedResponsesSelector } from "./responses-completed-case.mts";
import { acquisitionMetadataFile, acquisitionRequestFile, acquisitionSDKFile, digest, officialClientPin,
  officialResponseLimit, openAICompletedResponses } from "./official-profile.mts";
import { recordOfficialResponses, startRecordingProxy } from "./record.mts";
import { checkFixtureEvidence } from "./coverage-inventory.mts";

const text = "openai/recorded/responses-completed-text";
const tool = "openai/recorded/responses-sequential-function";
const json = "openai/recorded/responses-strict-json";
const nativeKey = "test-only-responses-native-token";
const localToken = "test-only-responses-loopback-token";
const callID = "call_observed_in_turn_one";
const args = '{ "marker": "blue" }';
const pin = officialClientPin("openai");

function mockEvents(selector: CompletedResponsesSelector, index = 0, output?: string,
  { forceFunction = false, fields = {} }: { forceFunction?: boolean; fields?: Record<string, unknown> } = {}) {
  const response = { id: `resp_mock_${index}`, object: "response", model: "gpt-4.1-mini-2025-04-14", error: null, incomplete_details: null };
  const start = { ...response, status: "in_progress", output: [] };
  const functionTurn = forceFunction || (selector === tool && index === 0);
  const value = output ?? (functionTurn ? args : selector === json ? '{"color":"blue","count":2}' : selector === tool ? "blue-echo-ok" : "BLUE");
  const part = { type: "output_text", annotations: [], text: value };
  const item = functionTurn ? { type: "function_call", id: "fc_mock", call_id: callID, name: "echo_marker", arguments: value, ...fields }
    : { type: "message", id: "msg_mock", role: "assistant", content: [part], ...fields };
  const added = { ...item, ...(functionTurn ? { arguments: "" } : { content: [] }), status: "in_progress" };
  const closed = { ...item, status: "completed" };
  const usage = { input_tokens: 35, output_tokens: 12, total_tokens: 47,
    input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 } };
  const target = { output_index: 0, item_id: item.id };
  const content = { ...target, content_index: 0 };
  const deltas = [value.slice(0, 2), value.slice(2)];
  return [
    { type: "response.created", response: start },
    { type: "response.in_progress", response: start },
    { type: "response.output_item.added", output_index: 0, item: added },
    ...(functionTurn ? [
      ...deltas.map(delta => ({ type: "response.function_call_arguments.delta", ...target, delta })),
      { type: "response.function_call_arguments.done", ...target, arguments: value },
    ] : [
      { type: "response.content_part.added", ...content, part: { ...part, text: "" } },
      ...deltas.map(delta => ({ type: "response.output_text.delta", ...content, delta })),
      { type: "response.output_text.done", ...content, text: value },
      { type: "response.content_part.done", ...content, part },
    ]),
    { type: "response.output_item.done", output_index: 0, item: closed },
    { type: "response.completed", response: { ...response, status: "completed", output: [closed], usage } },
  ].map((event, sequence_number) => ({ ...event, sequence_number }));
}

function sse(events: readonly { type: string }[]) {
  return Buffer.from(": test-double transport\r\n\r\n" + events.map(event => `event: ${event.type}\r\ndata: ${JSON.stringify(event)}\r\n\r\n`).join(""));
}

function hiddenDuplicateMember() {
  const escapedKey = "\\u0074" + nativeKey.slice(1);
  return Buffer.from(sse(mockEvents(json)).toString("utf8").replace('data: {', `data: {"opaque":"${escapedKey}","opaque":"public",`));
}

function hiddenJSONLiteral() {
  const hidden = JSON.stringify('"\\u0074' + nativeKey.slice(1) + '"');
  return Buffer.from(sse(mockEvents(tool)).toString("utf8").replace('data: {', `data: {"opaque":${hidden},`));
}

function reportedOutputText(output_text: string) {
  return sse(mockEvents(text).map(event => event.type === "response.completed" && "response" in event ?
    { ...event, response: { ...event.response, output_text } } : event));
}

function duplicateTerminalOutputText() {
  return Buffer.from(reportedOutputText("BLUE").toString("utf8").replace('"output_text":"BLUE"', '"output_\\u0074ext":"RED","output_text":"BLUE"'));
}

function sandbox(t: TestContext, selector: CompletedResponsesSelector) {
  const root = fs.mkdtempSync(join(tmpdir(), "responses-completed-test-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const dir = join(root, "testdata", "inbound", selector);
  fs.mkdirSync(dir, { recursive: true });
  const configPath = join(dir, "config.yaml");
  const config = Buffer.from(JSON.stringify(completedResponsesCase(selector).config));
  fs.writeFileSync(configPath, config);
  return { root, dir, configPath, config };
}

type MockResponse = { body: Buffer; statusCode?: number; complete?: boolean; headers?: Record<string, string> };

function interceptHTTPS(t: TestContext, ...responses: MockResponse[]) {
  const outbound: Buffer[] = [];
  let index = 0;
  const mock = t.mock.method(https, "request", (_request: https.RequestOptions, respond: (res: unknown) => void) => {
    const answer = responses[index++];
    const chunks: Buffer[] = [];
    return new Writable({
      write(chunk: Buffer, _encoding, done) { chunks.push(chunk); done(); },
      final(done) {
        outbound.push(Buffer.concat(chunks));
        if (!answer) { done(new Error("test blocks an unexpected outbound request")); return; }
        const { body, statusCode = 200, complete = true, headers = {} } = answer;
        respond(Object.assign(Readable.from([body.subarray(0, 11), body.subarray(11)]), {
          statusCode, complete, headers: { "content-type": "text/event-stream", ...headers },
        }));
        done();
      },
    });
  });
  syncBuiltinESMExports();
  t.after(() => { mock.mock.restore(); syncBuiltinESMExports(); });
  return { mock, outbound };
}

test("completed Responses preflight reads only an exact public config and never opens a listener or attempts egress", async t => {
  const { mock } = interceptHTTPS(t);
  const listener = t.mock.method(Server.prototype, "listen", () => { throw new Error("test blocks a listener"); });
  for (const selector of [text, tool, json] as const) {
    const { root, dir, configPath, config } = sandbox(t, selector);
    await recordOfficialResponses(root, selector, true, undefined);
    assert.deepEqual(fs.readdirSync(dir), ["config.yaml"]);
    assert.deepEqual(fs.readFileSync(configPath), config);
    await assert.rejects(recordOfficialResponses(root, selector, false, undefined), /API_KEY is absent/);
    await assert.rejects(recordOfficialResponses(root, selector.replace("openai/recorded/", ""), true, undefined), /one exact --scenario/);
    fs.appendFileSync(configPath, Buffer.alloc(responsesRequestLimit, 32));
    await assert.rejects(recordOfficialResponses(root, selector, true, undefined), /fresh config-only/);
    fs.writeFileSync(configPath, JSON.stringify({ ...completedResponsesCase(selector).config, prompt: "Other input" }));
    await assert.rejects(recordOfficialResponses(root, selector, true, undefined), /approved Responses config/);
  }
  assert.equal(listener.mock.callCount(), 0);
  assert.equal(mock.mock.callCount(), 0);
});

test("completed Responses records exact byte intent and replays independent official SDK observations against local test doubles", async t => {
  for (const selector of [text, tool, json] as const) await t.test(selector, async t => {
    const { root, dir, config } = sandbox(t, selector);
    const { count, inputFiles } = completedResponsesCase(selector);
    const payloads = inputFiles.map((_, index) => sse(mockEvents(selector, index)));
    const { mock, outbound } = interceptHTTPS(t, ...payloads.map(body => ({ body })));
    const written = new Map<string, Buffer>([["config.yaml", config]]);
    const writer = t.mock.method(fs, "writeFileSync", (path: string, data: string | Buffer) => {
      assert.ok(dirname(dirname(path)) === dir && basename(dirname(path)).startsWith(".recording-"), "unexpected test write");
      written.set(basename(path), Buffer.from(data));
      if (basename(path) === acquisitionMetadataFile) throw new Error("test stops before publishing any mock evidence");
    });
    syncBuiltinESMExports();
    try { await assert.rejects(recordOfficialResponses(root, selector, false, nativeKey), /test stops before publishing/); }
    finally { writer.mock.restore(); syncBuiltinESMExports(); }
    assert.deepEqual(fs.readdirSync(dir), ["config.yaml"]);
    assert.equal(mock.mock.callCount(), count);
    for (const [index, call] of mock.mock.calls.entries()) {
      const [request] = call.arguments;
      assert.ok(typeof request === "object" && "path" in request);
      assert.equal(request.hostname, "api.openai.com");
      assert.equal(request.port, 443);
      assert.equal(request.path, "/v1/responses");
      assert.equal(request.method, "POST");
      assert.equal(request.rejectUnauthorized, true);
      assert.deepEqual(request.headers, { authorization: `Bearer ${nativeKey}`, "content-type": "application/json",
        "content-length": String(outbound[index].length), host: "api.openai.com" });
      assert.deepEqual(written.get(inputFiles[index]), payloads[index]);
    }
    const requests = outbound.map(bytes => JSON.parse(bytes.toString("utf8")));
    assert.deepEqual(requests[0], completedResponsesRequest(selector, 0));
    if (selector === tool) {
      const declaration = requests[0].tools?.[0];
      assert.ok(declaration?.type === "function" && declaration.strict);
      assert.deepEqual(requests[0].tool_choice, { type: "function", name: "echo_marker" });
      assert.equal(requests[1].parallel_tool_calls, false);
      assert.equal(requests[1].tool_choice, "none");
      assert.equal(requests[1].previous_response_id, undefined);
      assert.deepEqual(requests[1].input.slice(1), [
        { type: "function_call", call_id: callID, name: "echo_marker", arguments: args },
        { type: "function_call_output", call_id: callID, output: '{"receipt":"blue-echo-ok"}' },
      ]);
    }
    if (selector === json) {
      const format = requests[0].text?.format;
      assert.ok(format?.type === "json_schema" && format.strict);
    }
    const readText = (name: string) => written.get(name)!.toString("utf8");
    const snapshots = readText(acquisitionRequestFile).trim().split("\n").map(line => JSON.parse(line));
    assert.deepEqual(snapshots, requests.map(body => ({ method: "POST", path: "/v1/responses", headers: {
      authorization: "<redacted>", "content-type": "application/json",
    }, body })));
    const metadata = JSON.parse(readText(acquisitionMetadataFile));
    assert.deepEqual(metadata.client, { name: "openai-node", version: pin });
    assert.deepEqual(metadata.inputs, Object.fromEntries([...written].filter(([name]) => name !== acquisitionMetadataFile).map(([name, bytes]) => [name, digest(bytes)])));
    assert.ok([...written.values()].every(bytes => !bytes.includes(nativeKey)), "native key must never be saved");
    const observedSDK = JSON.parse(readText(acquisitionSDKFile));
    assert.equal(observedSDK.length, count);
    assert.ok(observedSDK.every((capture: { snapshots: unknown[] }) => capture.snapshots.length === 2));
    assert.deepEqual(observedSDK.map((capture: { parsed: unknown }) => capture.parsed),
      selector === tool ? [{ marker: "blue" }, null] : selector === json ? [{ color: "blue", count: 2 }] : [null]);
    assert.throws(() => loadCompletedResponsesCase(root, selector, pin), /complete successful Responses acquisition/);

    for (const name of written.keys()) if (name !== "config.yaml") fs.writeFileSync(join(dir, name), "test placeholder; no recording persisted\n");
    const read = fs.readFileSync;
    const reader = t.mock.method(fs, "readFileSync", (path: Parameters<typeof read>[0], options?: Parameters<typeof read>[1]) => {
      const bytes = typeof path === "string" && dirname(path) === dir ? written.get(basename(path)) : undefined;
      return bytes ?? (options ? read(path, options) : read(path));
    });
    syncBuiltinESMExports();
    t.after(() => { reader.mock.restore(); syncBuiltinESMExports(); });
    const recording = loadCompletedResponsesCase(root, selector, pin);
    assert.equal(checkFixtureEvidence(root, pin).directResponsesCount, 1);
    assert.deepEqual(await replayCompletedResponsesCase(recording), observedSDK);
    assert.equal(mock.mock.callCount(), count, "offline replay attempted native egress");
    assert.throws(() => loadCompletedResponsesCase(root, selector, "6.49.0"), /SDK pin differs/);
    written.set(inputFiles[0], Buffer.concat([payloads[0], Buffer.from("\n")]));
    assert.throws(() => loadCompletedResponsesCase(root, selector, pin), /did not match their provenance/);
    written.set(inputFiles[0], payloads[0]);
    if (selector === text) {
      const originalMeta = written.get(acquisitionMetadataFile)!;
      for (const [contradictory, error] of [
        [reportedOutputText("RED"), /terminal output_text differs/],
        [duplicateTerminalOutputText(), /invalid completed Responses native SSE envelope/],
      ] as const) {
        written.set(inputFiles[0], contradictory);
        written.set(acquisitionMetadataFile, Buffer.from(JSON.stringify({ ...metadata, inputs: { ...metadata.inputs, [inputFiles[0]]: digest(contradictory) } })));
        assert.throws(() => loadCompletedResponsesCase(root, selector, pin), error);
        assert.equal(checkFixtureEvidence(root, pin).directResponsesCount, 0);
      }
      written.set(inputFiles[0], payloads[0]);
      written.set(acquisitionMetadataFile, originalMeta);
    }
    fs.rmSync(join(dir, inputFiles.at(-1)!));
    assert.throws(() => loadCompletedResponsesCase(root, selector, pin), /complete successful Responses acquisition/);
    fs.writeFileSync(join(dir, inputFiles.at(-1)!), "test placeholder; no recording persisted\n");

    const editedRequests = Buffer.from(snapshots.map((snapshot, index) => JSON.stringify(index === 0 ? {
      ...snapshot, headers: { ...snapshot.headers, authorization: nativeKey },
    } : snapshot)).join("\n") + "\n");
    metadata.inputs[acquisitionRequestFile] = digest(editedRequests);
    written.set(acquisitionRequestFile, editedRequests);
    written.set(acquisitionMetadataFile, Buffer.from(JSON.stringify(metadata)));
    assert.throws(() => loadCompletedResponsesCase(root, selector, pin), /native request snapshots differ/);
    assert.equal(checkFixtureEvidence(root, pin).directResponsesCount, 0);
  });
});

test("completed Responses rejects incomplete or unsafe turns before relaying or publishing", async t => {
  const toolEvents = mockEvents(tool);
  const { count } = completedResponsesCase(tool);
  const options: { name: string; selector?: CompletedResponsesSelector; responses: MockResponse[]; key?: string; calls?: number }[] = [
    { name: "missing terminal", responses: [{ body: sse(toolEvents.slice(0, -1)) }] },
    { name: "dropped argument delta", responses: [{ body: sse(toolEvents.filter(event => event.sequence_number !== 3)) }] },
    { name: "wrong strict arguments", responses: [{ body: sse(mockEvents(tool, 0, '{"marker":"red"}')) }] },
    { name: "duplicate marker argument", responses: [{ body: sse(mockEvents(tool, 0, '{"marker":"red","marker":"blue"}')) }] },
    { name: "namespaced function is not the declared direct function", responses: [{ body: sse(mockEvents(tool, 0, args, { fields: { namespace: "other" } })) }] },
    { name: "incomplete transport with valid terminal", responses: [{ body: sse(toolEvents), complete: false }] },
    { name: "unexpected second tool", responses: [{ body: sse(toolEvents) }, { body: sse(mockEvents(tool, 1, args, { forceFunction: true })) }], calls: count },
    { name: "redirect", responses: [{ body: sse(toolEvents), statusCode: 307, headers: { location: "https://invalid.example" } }] },
    { name: "rate limit cannot retry", responses: [{ body: sse(toolEvents), statusCode: 429 }] },
    { name: "oversized response", responses: [{ body: Buffer.alloc(officialResponseLimit + 1) }] },
    { name: "strict JSON requires a schema match", selector: json, responses: [{ body: sse(mockEvents(json, 0, '{"color":"blue","count":"2"}')) }] },
    { name: "ambiguous strict JSON", selector: json, responses: [{ body: sse(mockEvents(json, 0, '{"color":"red","color":"blue","count":2}')) }] },
    { name: "commentary is not structured final output", selector: json, responses: [{ body: sse(mockEvents(json, 0, undefined, { fields: { phase: "commentary" } })) }] },
    { name: "escaped sensitive value in a duplicate native member", selector: json, responses: [{ body: hiddenDuplicateMember() }] },
    { name: "escaped sensitive value in a nested JSON string", responses: [{ body: hiddenJSONLiteral() }] },
    { name: "duplicate terminal output_text with a matching last value", selector: text, responses: [{ body: duplicateTerminalOutputText() }] },
    { name: "completed text with an unclosed content part", selector: text, responses: [{ body: sse(mockEvents(text).filter(e => e.type !== "response.content_part.done")) }] },
    { name: "sensitive assembled JSON value", selector: json, key: '{"color":"blue","count":2}', responses: [{ body: sse(mockEvents(json)) }] },
    { name: "sensitive deterministic receipt is not forwarded", key: "blue-echo-ok", responses: [{ body: sse(toolEvents) }] },
  ];
  for (const tc of options) await t.test(tc.name, async t => {
    const selector = tc.selector ?? tool;
    const { root, dir } = sandbox(t, selector);
    const { mock } = interceptHTTPS(t, ...tc.responses);
    await assert.rejects(recordOfficialResponses(root, selector, false, tc.key ?? nativeKey));
    assert.equal(mock.mock.callCount(), tc.calls ?? 1);
    assert.deepEqual(fs.readdirSync(dir), ["config.yaml"]);
  });
});

test("completed Responses proxy refuses oversized, altered, or unauthorized local requests before native egress", async t => {
  const { mock } = interceptHTTPS(t);
  const request = completedResponsesRequest(tool, 0);
  for (const tc of [
    { body: JSON.stringify(request) + " ".repeat(responsesRequestLimit) },
    { body: JSON.stringify({ ...request, max_output_tokens: 128 }) },
    { body: JSON.stringify(request), headers: { "x-api-key": "not-authorized" } },
    { body: JSON.stringify(request), headers: { authorization: "Bearer unintended-token" } },
    { body: JSON.stringify(request), path: "/v1/responses?extra=yes" },
  ]) {
    const onRequest = t.mock.fn();
    const proxy = await startRecordingProxy({ provider: "openai", onRequest, onResponse() {},
      official: { protocol: openAICompletedResponses, apiKey: nativeKey, proxyToken: localToken, requests: [request], completedSelector: tool } });
    try {
      const response = await fetch(`http://127.0.0.1:${proxy.port}${tc.path ?? "/v1/responses"}`, { method: "POST", body: tc.body,
        headers: { authorization: `Bearer ${localToken}`, "content-type": "application/json", ...tc.headers } as Record<string, string> }).catch(() => undefined);
      assert.ok(!response || response.status === 400);
      assert.equal(proxy.requestCount, 1);
      assert.ok(proxy.errors.length > 0);
      assert.equal(onRequest.mock.callCount(), 0);
    } finally { await proxy.close(); }
  }
  assert.equal(mock.mock.callCount(), 0);
});

test("completed Responses screens values before the SDK can see the native body", async t => {
  for (const [name, selector, apiKey, body] of [
    ["assembled value", json, '{"color":"blue","count":2}', sse(mockEvents(json))],
    ["escaped value in a duplicate member", json, nativeKey, hiddenDuplicateMember()],
    ["escaped value in a nested string literal", tool, nativeKey, hiddenJSONLiteral()],
  ] as const) await t.test(name, async t => {
    const { mock } = interceptHTTPS(t, { body });
    assert.ok(!body.includes(apiKey));
    const request = completedResponsesRequest(selector, 0);
    const onResponse = t.mock.fn();
    const proxy = await startRecordingProxy({ provider: "openai", onRequest() {}, onResponse,
      official: { protocol: openAICompletedResponses, apiKey, proxyToken: localToken, requests: [request], completedSelector: selector } });
    try {
      await assert.rejects(fetch(`http://127.0.0.1:${proxy.port}/v1/responses`, { method: "POST", body: JSON.stringify(request),
        headers: { authorization: `Bearer ${localToken}`, "content-type": "application/json" } }));
      assert.equal(mock.mock.callCount(), 1);
      assert.equal(onResponse.mock.callCount(), 0);
      assert.deepEqual(proxy.errors, ["official Responses stream did not complete native SSE capture"]);
    } finally { await proxy.close(); }
  });
});

test("completed Responses refuses an oversized SDK observation before any evidence staging", async t => {
  const { root, dir } = sandbox(t, tool);
  const turns = [args, "blue-echo-ok"].map((value, index) => {
    const deltas = ["\n".repeat(730), ...Array<string>(232).fill(" "), value];
    const events = mockEvents(tool, index, deltas.join(""));
    const firstDelta = events.findIndex(event => "delta" in event);
    const template = events[firstDelta];
    events.splice(firstDelta, 2, ...deltas.map(delta => ({ ...template, delta })));
    const body = sse(events.map((event, sequence_number) => ({ ...event, sequence_number })));
    assert.ok(body.length <= officialResponseLimit);
    return { body };
  });
  const { mock } = interceptHTTPS(t, ...turns);
  const stage = t.mock.method(fs, "mkdtempSync", () => { throw new Error("unexpected staging for oversized evidence"); });
  syncBuiltinESMExports();
  try {
    await assert.rejects(recordOfficialResponses(root, tool, false, nativeKey), /evidence exceeds its file limit: recorded-sdk.json/);
    assert.equal(mock.mock.callCount(), 2);
    assert.equal(stage.mock.callCount(), 0);
    assert.deepEqual(fs.readdirSync(dir), ["config.yaml"]);
  } finally { stage.mock.restore(); syncBuiltinESMExports(); }
});

test("completed Responses does not infer SDK deltas or accept a native delta omission from a matching terminal", () => {
  const events = mockEvents(tool);
  const bytes = sse(events);
  const native = checkCompletedResponsesNative(tool, 0, events);
  assert.throws(() => checkCompletedResponsesAcquisition(tool, 0, bytes, { ...native, snapshots: native.snapshots.slice(1) }), /SDK observation differs/);
  assert.throws(() => checkCompletedResponsesAcquisition(tool, 0, bytes, { ...native, parsed: null }), /SDK observation differs/);
  const dropped = events.filter(event => event.sequence_number !== 3).map((event, sequence_number) => ({ ...event, sequence_number }));
  assert.throws(() => checkCompletedResponsesAcquisition(tool, 0, sse(dropped), native), /arguments differ from assembled deltas/);
});
