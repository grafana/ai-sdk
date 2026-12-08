import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { once } from "node:events";
import { appendFileSync, copyFileSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { request as postRequest } from "node:http";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { checkResults, scope, selectRows, selector, type Result } from "./gateway-conformance-report.mts";
import { buildModuleEvidence, captureInboundDriver, checkInboundRequests, inboundInventory } from "./gateway-inbound.mts";
import { compareWireRow, invokeWireDriver, readWireCapture } from "./gateway.mts";
import { parseComparisonErrors, type RowResult } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";
import { chatAlias, chatAPI, chatExpectedFile, checkBackendBearer, checkChatCapture, discoverChatCases, loadChatCase, loadChatExpectation, mountedChatRequest } from "./gateway-inbound-scenarios.mts";
import { generateChatExpectation, generateMessagesExpectation } from "./gateway-generate-inbound.mts";
import { checkMessagesNativeRequests, discoverMessagesCases, loadMessagesCase, loadMessagesExpectation, messagesExpectedFile } from "./gateway-messages-fixtures.mts";
import { continueMessagesRequest } from "./gateway-messages-continuation.mts";
import { startReplayServer, type ReplaySession } from "./replay.mts";
const root = resolve(import.meta.dirname, "..");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const pins = { "openai-go": "go-test-pin", "openai-node": deps.openai, "anthropic-go": "go-test-pin", "anthropic-node": deps["@anthropic-ai/sdk"] };
const [go, node] = inboundInventory(root, pins).filter(row => row.scenario === "openai-compatible/recorded/simple-text");
const recording = loadChatCase(go.tc);
const { nativeRequest: request, capture } = loadChatExpectation(recording, pins["openai-node"]);
test("direct Messages expectations reproduce every applicable recording", async t => {
  const cases = discoverMessagesCases(root);
  const supported = cases.filter(tc => !tc.unsupported);
  assert.ok(supported.length && cases.some(tc => tc.unsupported), "expected both supported and explicitly excluded profiles");
  const actualIDs = inboundInventory(root, pins, cases).filter(row => row.inboundAPI === "anthropic-messages").map(row => row.id);
  assert.equal(actualIDs.length, supported.length * 2);
  assert.equal(new Set(actualIDs).size, actualIDs.length);
  for (const tc of supported) {
    const fixture = loadMessagesCase(tc);
    const version = pins["anthropic-node"];
    const expected = loadMessagesExpectation(fixture, version);
    assert.deepEqual(await generateMessagesExpectation(fixture, version, t.signal), expected, tc.name);
  }
});

test("recorded Messages continuation depends on observed calls and an independent native request contract", () => {
  const fixture = discoverMessagesCases(root).filter(tc => !tc.unsupported).map(loadMessagesCase).find(tc =>
    tc.requests.length > 1 && Array.isArray(tc.requests[0].tools) && tc.requests[0].tools.some(tool => tool.strict === true));
  assert.ok(fixture, "need a recorded multi-tool case with explicit strictness");
  const expected = loadMessagesExpectation(fixture, pins["anthropic-node"]);
  const capture = structuredClone(expected.captures[0]);
  const call = capture.message.content.find(block => block.type === "tool_use");
  assert.ok(call);
  call.id += "-witness";
  const request = continueMessagesRequest(fixture.requests[0], capture, fixture.requests[1]);
  const results = request.messages.at(-1)?.content as { tool_use_id: string }[];
  assert.ok(results.some(result => result.tool_use_id === call.id), "tool result uses the SDK-observed ID, not the snapshot ID");
  call.input = { unexpected: true };
  assert.throws(() => continueMessagesRequest(fixture.requests[0], capture, fixture.requests[1]), /tool arguments differ/);

  const malformed = structuredClone(expected.nativeRequests);
  const requestBody = malformed[0].body as { tools: { strict?: boolean }[] };
  requestBody.tools.find(tool => tool.strict === true)!.strict = false;
  assert.throws(() => checkMessagesNativeRequests(malformed, expected.nativeRequests, fixture.recorded, true), /Messages native request at exchange 1/);
});

test("an applicable Messages case is discovered without an expectation and fails closed when it is absent", () => {
  const source = discoverMessagesCases(root).find(tc => !tc.unsupported);
  assert.ok(source);
  const recording = loadMessagesCase(source);
  const directory = mkdtempSync(join(tmpdir(), "inbound-messages-discovery-"));
  try {
    const fixture = join(directory, source.name);
    mkdirSync(fixture, { recursive: true });
    for (const file of Object.keys(recording.inputs)) copyFileSync(join(source.dir, file), join(fixture, file));
    const [only] = discoverMessagesCases(directory);
    assert.equal(only.name, source.name);
    assert.equal(only.unsupported, undefined);
    assert.throws(() => loadMessagesExpectation(loadMessagesCase(only), pins["anthropic-node"]), new RegExp(messagesExpectedFile));
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

function passed(row: Result | typeof go): Result {
  return { ...row, selector: selector(row), failedStage: null, outcome: "passed", invoked: true, errors: [] };
}

test("the exact row selector does not imply full lane or Gateway coverage", () => {
  assert.equal(scope({}), "full-gateway");
  assert.equal(scope({ lane: "inbound" }), "full-lane");
  assert.equal(scope({ id: go.id }), "filtered");
  assert.deepEqual(selectRows([go, node], { id: go.id }), [go]);
  assert.deepEqual(selectRows([go, node], { lane: "inbound", scenario: go.scenario, nativeBackend: chatAPI, client: "openai-node" }), [node]);
  assert.throws(() => selectRows([go, node], { id: "" }), /no rows matched/);
});

test("reconciliation fails closed independently of emitted result totals", () => {
  assert.deepEqual(checkResults([go, node], [passed(go), passed(node)]), []);
  assert.deepEqual(checkResults([go], [passed(go)]), []);
  assert.deepEqual(checkResults([go, node], [passed(go)]), [`missing result: ${node.id}`]);
  assert.deepEqual(checkResults([go, node], [passed(go), passed(go)]), [`duplicate result: ${go.id}`, `missing result: ${node.id}`]);
  assert.deepEqual(checkResults([go], [passed(go), passed(node)]), [`unexpected result: ${node.id}`]);
  assert.deepEqual(checkResults([go], [{ ...passed(go), invoked: false }]), [`passed without client invocation: ${go.id}`]);
  assert.deepEqual(checkResults([go], [{ ...passed(go), invoked: false, outcome: "not-executed" }]), [`client never invoked: ${go.id}`]);
});

test("the two Gateway entry points reject their own invalid selectors", async () => {
  const entry = (file: string, args: string[]) =>
    command(process.execPath, ["--import", "tsx", join(import.meta.dirname, file), ...args], { cwd: import.meta.dirname });
  await assert.rejects(entry("gateway.mts", ["--client", "invalid"]), /client must be go or typescript/);
  await assert.rejects(entry("gateway-conformance.mts", ["--row", "invalid"]), /no rows matched the Gateway inventory/);
});

test("the mise task preserves a relative output path with spaces", async () => {
  const caller = resolve(import.meta.dirname, "../..");
  const directory = mkdtempSync(join(tmpdir(), "gateway output "));
  try {
    const id = "providerwire/bedrock/recorded/assistant-prefill-whitespace/go";
    const execution = spawnSync("mise", ["run", "gateway-conformance", "--", "--row", id,
      "--output", relative(caller, directory)], {
      cwd: caller, encoding: "utf8", timeout: 10_000, env: { ...process.env, GRAFANA_VERSION: "" },
    });
    assert.equal(execution.status, 1, execution.stderr);
    const entries = readdirSync(directory);
    assert.equal(entries.length, 1, execution.stderr);
    assert.match(readFileSync(join(directory, entries[0], "report.json"), "utf8"), new RegExp(id));
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
});

test("inbound build evidence includes local and explicit-version replacements", () => {
  const lines = [
    "gateway: go1.27.4", "\tpath\texample.com/gateway", "\tdep\texample.com/local\tv1.0.0",
    "\t=>\t../local\t(devel)", "\tdep\texample.com/remote\tv1.0.0",
    "\t=>\texample.com/remote\tv1.1.0\th1:sum", "\tbuild\tvcs.revision=abc",
  ];
  assert.deepEqual(buildModuleEvidence(lines.join("\n")), lines.slice(1));
});

test("a silent or malformed ProviderWire driver cannot pass", () => {
  assert.throws(() => readWireCapture(""));
  assert.throws(() => parseComparisonErrors(""));
  assert.throws(() => readWireCapture("{}"), /invalid client capture/);
  assert.throws(() => parseComparisonErrors('"looks empty"'), /invalid comparison output/);
  assert.deepEqual(parseComparisonErrors("[]"), []);
  assert.deepEqual(readWireCapture('{"chunks":[],"usage":[],"object":null,"outputFailure":"schema-validation"}'),
    { chunks: [], usage: [], object: null, outputFailure: "schema-validation" });
});

test("attempt evidence distinguishes a spawned driver from missing or canceled commands", async () => {
  let spawned = 0;
  const onSpawn = () => { spawned++; };
  await assert.rejects(command("missing-gateway-test-driver-executable", [], { onSpawn }), /ENOENT/);
  await assert.rejects(command(process.execPath, ["-e", ""], { onSpawn, signal: AbortSignal.abort() }), /command canceled/);
  assert.equal(spawned, 0);
  assert.equal(await command(process.execPath, ["-e", 'console.log("[]")'], { onSpawn }), "[]\n");
  assert.equal(spawned, 1);
});

test("ProviderWire keeps dispatch failure and malformed output evidence separate", async () => {
  const initial: Pick<RowResult, "invoked" | "outcome" | "stage"> = { invoked: false, outcome: "failed", stage: "harness" };
  const missing = { ...initial };
  const evidence: Record<string, unknown> = {};
  await assert.rejects(invokeWireDriver(missing, evidence, "missing-gateway-test-driver-executable", []), /ENOENT/);
  assert.deepEqual(missing, { invoked: false, outcome: "not-executed", stage: "execution" });
  assert.deepEqual(evidence, {});

  const invalid = { ...initial };
  await assert.rejects(invokeWireDriver(invalid, evidence, process.execPath, ["-e", 'console.log(JSON.stringify({error:"diagnostic"}))']), /invalid client capture/);
  assert.deepEqual(invalid, { invoked: true, outcome: "failed", stage: "harness" });
  assert.equal(evidence.driverOutput, '{"error":"diagnostic"}\n');
});

test("ProviderWire retains replay failures discovered while comparing", async () => {
  const signal = new AbortController().signal;
  const result: Pick<RowResult, "errors" | "outcome" | "stage"> = { errors: [], outcome: "failed", stage: "comparison" };
  const session: ReplaySession = { requests: [], errors: [], requestCount: 1 };
  await compareWireRow(result, session, signal, async () => {
    await Promise.resolve();
    session.errors.push("late native request abort");
    return '["oracle mismatch"]';
  });
  assert.equal(result.stage, "comparison");
  assert.deepEqual(result.errors, ["oracle mismatch", "captured 0 of 1 native requests", "late native request abort"]);

  const incomplete: typeof result = { errors: [], outcome: "failed", stage: "comparison" };
  await compareWireRow(incomplete, { ...session, errors: [] }, signal, async () => "[]");
  assert.equal(incomplete.stage, "harness");
  assert.deepEqual(incomplete.errors, ["captured 0 of 1 native requests"]);

  const executionFailure: typeof result = { errors: ["client exited"], outcome: "failed", stage: "execution" };
  await compareWireRow(executionFailure, session, signal, async () => '["oracle mismatch"]');
  assert.equal(executionFailure.stage, "execution");
  assert.deepEqual(executionFailure.errors, ["client exited", "oracle mismatch", "captured 0 of 1 native requests", "late native request abort"]);

  const launchFailure: typeof result = { errors: ["missing executable"], outcome: "not-executed", stage: "execution" };
  let compared = false;
  await compareWireRow(launchFailure, session, signal, async () => { compared = true; return "[]"; });
  assert.equal(compared, false);
  assert.equal(launchFailure.stage, "execution");
  assert.equal(launchFailure.errors[0], "missing executable");
});

test("inbound command failure records whether its driver ran", async () => {
  const missing: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
  await assert.rejects(captureInboundDriver(missing, "missing-gateway-test-driver-executable", []), /ENOENT/);
  assert.deepEqual(missing, { invoked: false, outcome: "not-executed" });

  const silent: Pick<Result, "invoked" | "outcome"> = { ...missing };
  await assert.rejects(captureInboundDriver(silent, process.execPath, ["-e", ""]));
  assert.deepEqual(silent, { invoked: true, outcome: "failed" });

  const invalid: Pick<Result, "invoked" | "outcome"> = { ...missing };
  assert.deepEqual(await captureInboundDriver(invalid, process.execPath, ["-e", 'console.log("{}")']), {});
  assert.deepEqual(invalid, { invoked: true, outcome: "failed" });
});

test("recorded case discovery and direct generation do not require case code or a golden", async () => {
  const directory = mkdtempSync(join(tmpdir(), "recorded-chat-probe-"));
  try {
    const fixture = join(directory, "openai-compatible", "recorded", "additional");
    mkdirSync(fixture, { recursive: true });
    const [tc] = discoverChatCases(directory);
    assert.deepEqual(inboundInventory(directory, pins, []).map(row => row.scenario), [tc.name, tc.name]);
    assert.throws(() => loadChatCase(tc), /streaming input|no replay inputs/);
    for (const file of Object.keys(recording.inputs)) copyFileSync(join(recording.tc.dir, file), join(fixture, file));
    const copied = loadChatCase(tc);
    assert.throws(() => loadChatExpectation(copied, pins["openai-node"]), /expected-inbound-chat/);
    const generated = await generateChatExpectation(copied, pins["openai-node"], AbortSignal.timeout(10_000));
    assert.deepEqual(generated.capture, capture);
    writeFileSync(join(fixture, chatExpectedFile), JSON.stringify(generated));
    assert.deepEqual(loadChatExpectation(copied, pins["openai-node"]), generated);
    assert.throws(() => loadChatExpectation(copied, "wrong-pin"), /stale Chat reference SDK/);
    appendFileSync(join(fixture, "config.yaml"), "\n");
    assert.throws(() => loadChatExpectation(loadChatCase(tc), pins["openai-node"]), /stale Chat recording/);
    assert.throws(() => inboundInventory(directory, { ...pins, "openai-go": "" }, []), /missing pin/);
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
});

test("mounted Chat input preserves recorded omissions while direct replay makes policy explicit", () => {
  let omittedStrict = false;
  let omittedStore = false;
  for (const tc of discoverChatCases(root)) {
    const fixture = loadChatCase(tc);
    assert.deepEqual(mountedChatRequest(fixture), { ...fixture.request, model: chatAlias });
    if (fixture.request.store === undefined) omittedStore = true;
    assert.equal(fixture.referenceRequest.store, false);
    if (Array.isArray(fixture.request.tools)) {
      for (const tool of fixture.request.tools) if (tool.function.strict === undefined) omittedStrict = true;
    }
  }
  assert.ok(omittedStore, "at least one recorded request omits store");
  assert.ok(omittedStrict, "at least one recorded function omits strict");
});

test("a successful SDK capture cannot mask a wrong native request", () => {
  checkChatCapture(capture);
  const captured = { ...request, bodyJSON: JSON.stringify(request.body) };
  checkInboundRequests(request, { requests: [captured], requestCount: 1, errors: [] });
  assert.throws(() => checkInboundRequests(request, { requests: [], requestCount: 0, errors: [] }), /expected one native/);
  for (const wrong of [{ ...captured, path: "/v1/responses" }, { ...captured, body: { ...recording.request, store: true } }]) {
    assert.throws(() => checkInboundRequests(request, { requests: [wrong], requestCount: 1, errors: [] }), /differs from direct SDK/);
  }
});

test("correct text cannot mask missing or duplicate terminal reasons", () => {
  assert.throws(() => checkChatCapture({ ...capture, finishes: [] }), /terminal choice/);
  assert.throws(() => checkChatCapture({ ...capture, finishes: [...capture.finishes, ...capture.finishes] }), /terminal choice/);
  assert.throws(() => checkChatCapture({ ...capture, completed: false }), /did not complete/);
});

test("a second native request with an incomplete body cannot pass the inbound oracle", async () => {
  const replay = await startReplayServer(recording.tc.provider);
  const session = replay.activate(go.id, recording.fixture);
  try {
    const url = replay.url + request.path;
    const response = await fetch(url, { method: "POST", body: JSON.stringify(request.body) });
    assert.equal(response.status, 200);
    await response.text();
    const pending = postRequest(url, {
      method: "POST", headers: { expect: "100-continue", "content-length": 16 }, signal: AbortSignal.timeout(2_000),
    });
    const continued = once(pending, "continue");
    pending.flushHeaders();
    await continued;
    pending.on("error", () => {});
  } finally {
    replay.deactivate();
    await replay.close();
  }
  assert.equal(session.requests.length, 1);
  assert.throws(() => checkInboundRequests(request, session), /captured 1 of 2 native requests/);
});

test("replay reports fixture consumption, extra captures, and out-of-row requests separately", async () => {
  const replay = await startReplayServer(recording.tc.provider);
  const { fixture } = recording;
  const post = async () => {
    const response = await fetch(replay.url + request.path, { method: "POST", body: JSON.stringify(request.body) });
    await response.text();
    return response.status;
  };
  try {
    const missing = replay.activate(go.id, fixture);
    replay.deactivate();
    assert.throws(() => checkInboundRequests(request, missing), /consumed 0 of 1 inputs/);

    const extra = replay.activate(node.id, fixture);
    assert.equal(await post(), 200);
    assert.equal(await post(), 500);
    replay.deactivate();
    assert.equal(extra.requestCount, 2);
    assert.equal(extra.requests.length, 2);
    assert.throws(() => checkInboundRequests(request, extra), /received an extra request/);
    assert.equal(await post(), 409);
  } finally {
    await replay.close();
  }
  assert.equal(replay.stray.length, 1);
  assert.match(replay.stray[0], /outside its row/);
});

test("recorded replay checks the credential before redacting the request snapshot", async () => {
  const replay = await startReplayServer(recording.tc.provider, undefined, req => checkBackendBearer(req.headers, "backend-test-key"));
  try {
    const session = replay.activate(go.id, recording.fixture);
    const bad = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer inbound-test-key", "content-type": "application/json" }, body: JSON.stringify(request.body),
    });
    assert.equal(bad.status, 400);
    await bad.text();
    assert.match(session.errors[0], /backend bearer credential/);
    assert.equal(session.requestCount, 1);
    assert.deepEqual(session.requests, []);
    assert.doesNotMatch(JSON.stringify(session), /(?:inbound|backend)-test-key/);
    replay.deactivate();

    const fresh = replay.activate(node.id, recording.fixture);
    const bodyJSON = JSON.stringify(request.body, null, 2) + "\n";
    const good = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer backend-test-key", "content-type": "application/json" }, body: bodyJSON,
    });
    assert.equal(good.status, 200);
    assert.match(await good.text(), /"finish_reason":"stop"/);
    assert.deepEqual(fresh.errors, []);
    checkInboundRequests(request, fresh);
    assert.equal(fresh.requests[0].bodyJSON, bodyJSON);
    assert.doesNotMatch(JSON.stringify(fresh), /backend-test-key/);
  } finally {
    replay.deactivate();
    await replay.close();
  }
});
