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
import { officialProfileRoot, officialResponseLimit } from "./official-profile.mts";
import { checkResponsesReplayRequest, observeResponses, recordedStructuredValidator, responsesAPI, responsesRows } from "./gateway-responses-inbound.mts";
import { prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { captureResponsesWire } from "./gateway-responses-wire.mts";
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
  assert.deepEqual(rows.map(({ id }) => id), [
    "inbound/simple-text/openai-responses/openai-go", "inbound/simple-text/openai-responses/openai-node",
    "inbound/tool-call/openai-responses/openai-go", "inbound/tool-call/openai-responses/openai-node",
    "inbound/structured-json-output/openai-responses/openai-go", "inbound/structured-json-output/openai-responses/openai-node",
  ]);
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
    const capture: Parameters<typeof observeResponses>[0] = JSON.parse(json);
    assert.equal(observeResponses(capture, "openai-node").type, "message");
    for (const type of ["response.output_item.added", "response.output_item.done", "response.content_part.added", "response.output_text.delta", "response.completed"]) {
      const i = capture.events.findIndex(event => event.type === type);
      assert.ok(i >= 0, `recorded SDK event missing: ${type}`);
      const events = capture.events.toSpliced(i, 1);
      assert.throws(() => observeResponses({ ...capture, events }, "openai-node"), { name: "AssertionError" });
    }
    assert.throws(() => observeResponses({ ...capture, interim: capture.interim.slice(1) }, "openai-node"), /every interim event/);
    const { wire } = capture;
    assert.ok(wire);
    const terminal = wire.at(-1);
    assert.equal(terminal?.type, "response.completed");
    const { usage } = terminal.response;
    assert.ok(usage);
    const withoutOutput = structuredClone(terminal);
    Reflect.deleteProperty(withoutOutput.response, "output");
    const withoutCacheWrite = { ...terminal, response: { ...terminal.response, usage: structuredClone(usage) } };
    Reflect.deleteProperty(withoutCacheWrite.response.usage.input_tokens_details, "cache_write_tokens");
    assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), withoutOutput] }, "openai-node"), /missing the recorded item/);
    assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), withoutCacheWrite] }, "openai-node"), /invalid terminal usage/);
    const invalidTerminal: [Partial<typeof terminal.response>, RegExp][] = [
      [{ incomplete_details: { reason: "max_output_tokens" } }, /incomplete reason/],
      [{ error: { code: "server_error", message: "test" } }, /contains an error/],
    ];
    for (const [override, error] of invalidTerminal) {
      const changed = { ...terminal, response: { ...terminal.response, ...override } };
      assert.throws(() => observeResponses({ ...capture, wire: [...wire.slice(0, -1), changed] }, "openai-node"), error);
    }
    assert.equal(session.requestCount, 1);
  } finally {
    await replay.close();
  }
  assert.deepEqual(replayRequestErrors(session), []);
  assert.deepEqual(replay.stray, []);
});

test("structured replay requires the configured native format and synchronous validation", () => {
  const dir = join(root, "openai", "recorded", "structured-json-output");
  const [request] = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
  const { responseFormat } = loadConfig(dir);
  assert.ok(responseFormat);
  const body = request.body as { text: { format: { schema: Record<string, unknown> } } };
  const validate = recordedStructuredValidator(body, responseFormat);
  assert.ok(validate);
  validate(readFileSync(join(dir, "expected-object.json"), "utf8"));
  assert.throws(() => validate("{}"), /recorded request schema/);
  assert.throws(() => recordedStructuredValidator({}, responseFormat), /requires a native text format/);
  const schema = { ...responseFormat.schema, $async: true };
  assert.throws(() => recordedStructuredValidator({ text: { format: { ...body.text.format, schema } } }, { ...responseFormat, schema }), /synchronous/);
});

test("the independent Responses wire capture has a byte limit", async () => {
  const response = new Response(Buffer.alloc(officialResponseLimit + 1));
  await assert.rejects(captureResponsesWire(response), /exceeded the capture limit/);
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
    for (const [bearer, request, error] of [
      [caller, expected, /credential role/],
      [credential, { ...expected, store: true }, /differs from the recorded snapshot/],
    ] as const) {
      const session = replay.activate(tc.name, fixture);
      const options = { method: "POST", dispatcher, headers: { authorization: `Bearer ${bearer}`, "content-type": "application/json" }, body: JSON.stringify(request) };
      const response = await fetch(replay.url + "/v1/responses", options);
      assert.equal(response.status, 400);
      await response.text();
      replay.deactivate();
      assert.equal(session.requestCount, 1);
      assert.deepEqual(session.requests, []);
      assert.match(replayRequestErrors(session).join("\n"), error);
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
