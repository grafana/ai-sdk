import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { promisify } from "node:util";
import { loadConfig, parseRequestSnapshots } from "./common.mts";
import { commandEnvironment } from "./gateway-command.mts";
import { discoverGatewayInventory, inboundPins, pinnedModule } from "./gateway-conformance.mts";
import { inboundInventory } from "./gateway-inbound.mts";
import { discoverMatrix } from "./gateway-matrix.mts";
import { officialProfileRoot } from "./official-profile.mts";
import { checkResponsesReplayRequest, checkResponsesRequestBody, continueResponses, recordedStructuredValidator, redactResponsesEvidence, redactResponsesReplay, responsesAPI, responsesNativeRequests, responsesRows, responsesStrayErrors } from "./gateway-responses-inbound.mts";
import { compareResponses, observeResponses, type ResponsesCapture } from "./gateway-responses-observation.mts";
import { prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { captureResponsesWire, responsesWireLimit } from "./gateway-responses-wire.mts";
import { command } from "./gateway-runtime.mts";
import { loadReplayFixture, replayRequestErrors, startReplayServer } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const gateway = resolve(root, "../../ai-gateway");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;

async function testTLS(t: test.TestContext, wrongCertificate = false) {
  const directory = mkdtempSync(join(tmpdir(), "responses-replay-tls-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const tls = await prepareResponsesReplayTLS(directory, t.signal);
  if (!wrongCertificate) return { tls };
  const other = join(directory, "untrusted");
  mkdirSync(other);
  return { tls, wrong: await prepareResponsesReplayTLS(other, t.signal) };
}

function nodeTurn(baseURL: string, token: string, request: unknown, certificate: string) {
  return command(process.execPath, ["--import", "tsx", join(import.meta.dirname, "gateway-responses-node.mts")], {
    cwd: import.meta.dirname, input: { baseURL, token, request, certificate }, timeout: 20_000,
  });
}

test("Responses requires explicit selection and keeps both required inventories intact", () => {
  const inventory = (filter: Parameters<typeof discoverGatewayInventory>[3]) => discoverGatewayInventory(root, gateway, deps, filter);
  const defaults = inventory({});
  const goMod = readFileSync(join(gateway, "go.mod"), "utf8");
  const pins = inboundPins(goMod, deps);
  assert.deepEqual(defaults.wireRows.map(({ id }) => id), discoverMatrix(root).rows.map(({ id }) => id));
  assert.deepEqual(defaults.inbound, inboundInventory(officialProfileRoot(root), pins));
  assert.deepEqual(inventory({ lane: "inbound" }).rows, defaults.inbound);
  const { rows } = inventory({ lane: "inbound", nativeBackend: responsesAPI });
  assert.ok(rows.length > 0);
  for (const row of rows) {
    assert.deepEqual(inventory({ id: row.id }).rows, [row]);
    assert.equal(row.clientVersion, row.client === "openai-go" ? pinnedModule(goMod, "github.com/openai/openai-go/v4") : deps.openai);
  }
  assert.ok(defaults.inbound.filter(row => row.client === "openai-go").every(row => row.clientVersion === pinnedModule(goMod, "github.com/openai/openai-go/v3")));
  assert.throws(() => inventory({ id: "inbound/missing/openai-responses/openai-node" }), /no rows matched/);
});

test("a real SDK final response is not sufficient if interim or lifecycle evidence is lost", async t => {
  const { tls, wrong } = await testTLS(t, true);
  assert.ok(wrong);
  const [{ tc }] = responsesRows(root, { "openai-go": "unused", "openai-node": deps.openai });
  const [snapshot] = parseRequestSnapshots(readFileSync(join(tc.dir, "expected-requests.jsonl"), "utf8"));
  const request = { ...(snapshot.body as object), store: false };
  const replay = await startReplayServer("openai", undefined, undefined, tls);
  const session = replay.activate(tc.name, loadReplayFixture(tc));
  try {
    await assert.rejects(nodeTurn(replay.url + "/v1/", "direct-control", request, wrong.certificate), /DEPTH_ZERO_SELF_SIGNED_CERT|SELF_SIGNED_CERT_IN_CHAIN/);
    await promisify(execFile)(process.execPath, ["--import", "tsx", "--input-type=module", "--eval", `
      import assert from "node:assert/strict";
      import { readFileSync } from "node:fs";
      import { responsesTLSAgent } from "./gateway-responses-tls.mts";
      const dispatcher = responsesTLSAgent(readFileSync(process.argv[2]));
      try {
        await assert.rejects(fetch(process.argv[1], { dispatcher, redirect: "error" }),
          error => error.cause?.code === "DEPTH_ZERO_SELF_SIGNED_CERT");
      } finally {
        await dispatcher.destroy();
      }
    `, replay.url + "/v1/responses", wrong.certificate], {
      cwd: import.meta.dirname, env: { ...commandEnvironment(), NODE_TLS_REJECT_UNAUTHORIZED: "0" }, signal: t.signal, timeout: 20_000,
    });
    assert.equal(session.requestCount, 0, "untrusted certificate must not reach native HTTP replay");
    const json = await nodeTurn(replay.url + "/v1/", "direct-control", request, tls.certificate);
    const capture: ResponsesCapture = JSON.parse(json);
    assert.deepEqual(observeResponses(capture, "openai-node", "direct").outcomes.map(item => item.type), ["message"]);
    for (const type of ["response.output_item.added", "response.output_item.done", "response.content_part.added", "response.output_text.delta", "response.completed"]) {
      const i = capture.events.findIndex(event => event.type === type);
      assert.ok(i >= 0, `recorded SDK event missing: ${type}`);
      const events = capture.events.toSpliced(i, 1);
      assert.throws(() => observeResponses({ ...capture, events }, "openai-node", "direct"), { name: "AssertionError" });
    }
    assert.throws(() => observeResponses({ ...capture, interim: capture.interim.slice(1) }, "openai-node", "direct"), /every interim event/);
    const { wire } = capture;
    assert.ok(wire);
    const terminal = wire.at(-1);
    assert.equal(terminal?.type, "response.completed");
    const { usage } = terminal.response;
    assert.ok(usage);
    const withoutOutput = structuredClone(terminal);
    Reflect.deleteProperty(withoutOutput.response, "output");
    const withoutAnnotations = structuredClone(terminal);
    const message = withoutAnnotations.response.output[0];
    assert.equal(message.type, "message");
    Reflect.deleteProperty(message.content[0], "annotations");
    const withoutCacheWrite = { ...terminal, response: { ...terminal.response, usage: structuredClone(usage) } };
    Reflect.deleteProperty(withoutCacheWrite.response.usage.input_tokens_details, "cache_write_tokens");
    assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), withoutOutput] }, "openai-node", "direct"), /missing the recorded item/);
    assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), withoutAnnotations] }, "openai-node", "direct"), /empty output text annotations/);
    assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), withoutCacheWrite] }, "openai-node", "direct"), /invalid terminal usage/);
    const invalidTerminal: [Partial<typeof terminal.response>, RegExp][] = [
      [{ incomplete_details: { reason: "max_output_tokens" } }, /incomplete reason/],
      [{ error: { code: "server_error", message: "test" } }, /contains an error/],
    ];
    for (const [override, error] of invalidTerminal) {
      const changed = { ...terminal, response: { ...terminal.response, ...override } };
      assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), changed] }, "openai-node", "direct"), error);
    }
    const firstDelta = capture.events.findIndex(event => event.type === "response.output_text.delta");
    function fuseDeltas(events: ResponsesCapture["events"]) {
      const [first, next] = events.slice(firstDelta, firstDelta + 2);
      assert.equal(first.type, "response.output_text.delta");
      assert.equal(next.type, "response.output_text.delta");
      return events.toSpliced(firstDelta, 2, { ...next, delta: first.delta + next.delta })
        .map((event, sequence_number) => ({ ...event, sequence_number }));
    }
    const fused = observeResponses({
      ...capture, events: fuseDeltas(capture.events), wire: fuseDeltas(wire),
      interim: capture.interim.slice(1).map(delta => ({ ...delta, sequence: delta.sequence - 1 })),
    }, "openai-node", "direct");
    const original = observeResponses(capture, "openai-node", "direct");
    assert.deepEqual(fused.outcomes, original.outcomes);
    assert.throws(() => compareResponses([fused], [original]), /independent direct SDK observation/);
    assert.equal(session.requestCount, 1);
  } finally {
    await replay.close();
  }
  assert.deepEqual(replayRequestErrors(session), []);
  assert.deepEqual(replay.stray, []);
});

test("recorded tool continuation controls reject swapped sibling IDs, reordered fragments and stale calls", async t => {
  const { tls } = await testTLS(t);
  const replay = await startReplayServer("openai", undefined, undefined, tls);
  t.after(() => replay.close());
  for (const name of ["parallel-tool-calls", "multi-tool-chain"]) {
    await t.test(name, async () => {
      const tc = { name, dir: join(root, "openai", "recorded", name), provider: "openai" };
      const bodies = parseRequestSnapshots(readFileSync(join(tc.dir, "expected-requests.jsonl"), "utf8")).map(
        ({ body }) => ({ ...(body as Record<string, unknown>), store: false }),
      );
      const session = replay.activate(tc.name, loadReplayFixture(tc));
      const captures: ResponsesCapture[] = [];
      try {
        let request: Record<string, unknown> = bodies[0];
        for (const [turn, expected] of bodies.entries()) {
          assert.deepEqual(request, expected);
          const capture: ResponsesCapture = JSON.parse(await nodeTurn(replay.url + "/v1/", "direct-control", request, tls.certificate));
          observeResponses(capture, "openai-node", "direct");
          captures.push(capture);
          if (turn + 1 < bodies.length) request = continueResponses(request, capture, expected, bodies[turn + 1]);
        }
      } finally {
        replay.deactivate();
      }
      assert.deepEqual(replayRequestErrors(session), []);
      assert.equal(session.requestCount, bodies.length);
      const capture = captures[0];
      const events = structuredClone(capture.events);
      const delta = events.filter(event => event.type === "response.function_call_arguments.delta");
      assert.ok(delta.length >= 2);
      if (name === "parallel-tool-calls") {
        const [first, second] = capture.calls;
        assert.ok(first && second && first.call_id !== second.call_id);
        const interim = structuredClone(capture.interim);
        interim[0].itemID = interim[1].itemID;
        assert.throws(() => observeResponses({ ...capture, interim }, "openai-node", "direct"), /interim event differs in identity/);
        delta[0].item_id = delta[1].item_id;
        assert.throws(() => observeResponses({ ...capture, events }, "openai-node", "direct"), /belongs to another output item/);
        const continuation = continueResponses(bodies[0], capture, bodies[0], bodies[1]);
        const input = continuation.input as { type?: string; call_id?: string; output?: string }[];
        const outputs = input.filter(item => item.type === "function_call_output");
        assert.equal(outputs.length, 2);
        assert.notEqual(outputs[0].output, outputs[1].output);
        [outputs[0].output, outputs[1].output] = [outputs[1].output, outputs[0].output];
        const request = { method: "POST", url: "/v1/responses", headers: { host: "test", authorization: "Bearer backend", "content-type": "application/json" } };
        assert.throws(() => checkResponsesReplayRequest(request, Buffer.from(JSON.stringify(continuation)), bodies[1], {
          host: "test", credential: "backend", caller: "public-caller",
        }), /differs from the recorded snapshot/);
      } else {
        assert.notEqual(delta[0].delta, delta[1].delta);
        [delta[0].delta, delta[1].delta] = [delta[1].delta, delta[0].delta];
        assert.throws(() => observeResponses({ ...capture, events }, "openai-node", "direct"), { name: "AssertionError" });
        assert.throws(() => continueResponses(bodies[1], capture, bodies[1], bodies[2]), /calls do not belong to this recorded turn/);
      }
    });
  }
  assert.deepEqual(replay.stray, []);
});

test("a recorded reasoning continuation proves the outgoing SDK body and rejects incomplete reasoning", async t => {
  const { tls } = await testTLS(t);
  const tc = { name: "reasoning-tool-use", provider: "openai", dir: join(root, "openai", "recorded", "reasoning-tool-use") };
  const tapes = [1, 2].map(turn => readFileSync(join(tc.dir, `input-${turn}.chunks.txt`)));
  const bodies = parseRequestSnapshots(readFileSync(join(tc.dir, "expected-requests.jsonl"), "utf8")).map(
    ({ body }) => ({ ...(body as Record<string, unknown>), store: false }),
  );
  const expected = responsesNativeRequests(bodies, tapes).direct;
  const replay = await startReplayServer("openai", undefined, undefined, tls);
  const session = replay.activate(tc.name, loadReplayFixture(tc));
  const send = async (request: unknown) => JSON.parse(await nodeTurn(replay.url + "/v1/", "direct-control", request, tls.certificate)) as
    ResponsesCapture & { sentRequest: { input: { type?: string }[] } };
  try {
    const first = await send(bodies[0]);
    observeResponses(first, "openai-node", "direct");
    const wire = structuredClone(first.wire);
    assert.ok(wire);
    for (const event of wire) {
      if (event.type === "response.output_item.done" && event.item.type === "reasoning") event.item.status = "incomplete";
    }
    assert.throws(() => observeResponses({ ...first, wire }, "openai-node", "direct"), /output item must be completed/);

    const second = await send(continueResponses(bodies[0], first, bodies[0], bodies[1]));
    observeResponses(second, "openai-node", "direct");
    checkResponsesRequestBody(second.sentRequest, expected[1], "SDK request differs");
    const omitted = { ...second.sentRequest, input: second.sentRequest.input.filter(item => item.type !== "reasoning") };
    assert.equal(omitted.input.length, second.sentRequest.input.length - 1);
    assert.throws(() => checkResponsesRequestBody(omitted, expected[1], "SDK request differs"), /SDK request differs/);
  } finally {
    await replay.close();
  }
  assert.deepEqual(replayRequestErrors(session), []);
  assert.equal(session.requestCount, 2);
});

test("opaque reasoning redaction preserves artifact structure without relaxing request equality", () => {
  for (const opaque of ['"', "bad\\payload\nline"]) {
    const failedCapture = { final: { output: [{ type: "reasoning", encrypted_content: opaque }] } };
    const request = { input: [{ type: "reasoning", encrypted_content: opaque }] };
    const snapshot = { body: request, bodyJSON: JSON.stringify(request), method: "POST", path: "/v1/responses", headers: {} };
    const native = redactResponsesReplay({ requestCount: 1, requests: [snapshot], errors: [] });
    const artifact = redactResponsesEvidence({ failedCapture, native });
    const redacted = { input: [{ type: "reasoning", encrypted_content: "<redacted>" }] };
    assert.deepEqual(JSON.parse(JSON.stringify(artifact)), {
      failedCapture: { final: { output: [{ type: "reasoning", encrypted_content: "<redacted>" }] } },
      native: { requestCount: 1, requests: [{ ...snapshot, body: redacted, bodyJSON: JSON.stringify(redacted) }], errors: [] },
    });
    assert.throws(() => checkResponsesRequestBody(request, redacted, "SDK request differs"), {
      message: "SDK request differs",
    });
  }
});

test("structured replay requires the configured native format and synchronous validation", async () => {
  const dir = join(root, "openai", "recorded", "structured-json-output");
  const [request] = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
  const { responseFormat } = loadConfig(dir);
  assert.ok(responseFormat);
  const body = request.body as { text: { format: { schema: Record<string, unknown> } } };
  const validate = await recordedStructuredValidator(body, responseFormat);
  assert.ok(validate);
  validate(readFileSync(join(dir, "expected-object.json"), "utf8"));
  assert.throws(() => validate("{}"), /recorded request schema/);
  await assert.rejects(recordedStructuredValidator({}, responseFormat), /requires a native text format/);
  const schema = { ...responseFormat.schema, $async: true };
  await assert.rejects(recordedStructuredValidator({ text: { format: { ...body.text.format, schema } } }, { ...responseFormat, schema }), /synchronous/);
});

test("the independent Responses wire capture has a byte limit", async () => {
  const response = new Response(Buffer.alloc(responsesWireLimit + 1));
  await assert.rejects(captureResponsesWire(response), /exceeded the capture limit/);
});

test("stray Responses requests report counts without recording the URL", async t => {
  const { tls } = await testTLS(t);
  const replay = await startReplayServer("openai", undefined, undefined, tls);
  const dispatcher = responsesTLSAgent(tls.cert);
  const opaque = "stray-opaque-marker";
  try {
    const options = { method: "POST", dispatcher };
    const response = await fetch(replay.url + `/v1/responses?opaque=${opaque}`, options);
    assert.equal(response.status, 409);
    await response.text();
    assert.ok(replay.stray[0].includes(opaque));
    const report = JSON.stringify({ rows: [{ errors: responsesStrayErrors(replay) }] });
    assert.deepEqual(JSON.parse(report).rows[0].errors, ["unexpected native Responses requests outside replay turn: 1"]);
    assert.ok(!report.includes(opaque), "stray diagnostics exposed the native URL");
  } finally {
    await dispatcher.destroy();
    await replay.close();
  }
});

test("native request rejects the caller role and a changed recorded body", async t => {
  const { tls } = await testTLS(t);
  const [{ tc }] = responsesRows(root, { "openai-go": "unused", "openai-node": deps.openai });
  const [{ body }] = parseRequestSnapshots(readFileSync(join(tc.dir, "expected-requests.jsonl"), "utf8"));
  const expected = { ...(body as Record<string, unknown>), store: false };
  const caller = "public-caller";
  const credential = "backend-key";
  const replay = await startReplayServer("openai", undefined, (request, bytes) => {
    checkResponsesReplayRequest(request, bytes, expected, { host: new URL(replay.url).host, credential, caller });
  }, tls);
  const dispatcher = responsesTLSAgent(tls.cert);
  const fixture = loadReplayFixture(tc);
  try {
    const opaque = "misplaced-opaque-ciphertext";
    for (const [bearer, request, error] of [
      [caller, expected, /credential role/],
      [credential, { ...expected, store: true }, /differs from the recorded snapshot/],
      [credential, { ...expected, misplaced_reasoning: opaque }, /differs from the recorded snapshot/],
      [credential, JSON.stringify({ ...expected, encrypted_content: opaque }), /differs from the recorded snapshot/],
    ] as const) {
      const session = replay.activate(tc.name, fixture);
      const options = { method: "POST", dispatcher, headers: { authorization: `Bearer ${bearer}`, "content-type": "application/json" }, body: JSON.stringify(request) };
      const response = await fetch(replay.url + "/v1/responses", options);
      assert.equal(response.status, 400);
      await response.text();
      replay.deactivate();
      assert.equal(session.requestCount, 1);
      assert.deepEqual(session.requests, []);
      const diagnostic = replayRequestErrors(session).join("\n");
      assert.match(diagnostic, error);
      assert.ok(!diagnostic.includes(opaque), "native mismatch exposed opaque request data");
      assert.match(session.errors.join("\n"), /consumed 0 of 1/);
    }
    const session = replay.activate(tc.name, fixture);
    await assert.rejects(nodeTurn(replay.url + "/v1/", caller, expected, tls.certificate), /400 Invalid request snapshot/);
    replay.deactivate();
    assert.equal(session.requestCount, 1);
    assert.match(session.errors.join("\n"), /consumed 0 of 1/);
  } finally {
    await dispatcher.destroy();
    await replay.close();
  }
  assert.deepEqual(replay.stray, []);
});
