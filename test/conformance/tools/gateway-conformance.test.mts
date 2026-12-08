import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { request as postRequest } from "node:http";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { checkResults, scope, selectRows, selector, type Result } from "./gateway-conformance-report.mts";
import { buildModuleEvidence, captureInboundDriver, checkInboundRequests, inboundInventory } from "./gateway-inbound.mts";
import { compareWireRow, invokeWireDriver, readWireCapture } from "./gateway.mts";
import { parseComparisonErrors, type RowResult } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";
import { chatTextStream } from "./gateway-inbound-scenarios.mts";
import { startReplayServer, type ReplaySession } from "./replay.mts";
import type { RequestSnapshot } from "./common.mts";

const [go, node] = inboundInventory({ "openai-go": "go-test-pin", "openai-node": "node-test-pin" });
function passed(row: Result | typeof go): Result {
  return { ...row, selector: selector(row), failedStage: null, outcome: "passed", invoked: true, errors: [] };
}

test("the exact row selector does not imply full lane or Gateway coverage", () => {
  assert.equal(scope({}), "full-gateway");
  assert.equal(scope({ lane: "inbound" }), "full-lane");
  assert.equal(scope({ id: go.id }), "filtered");
  assert.deepEqual(selectRows([go, node], { id: go.id }), [go]);
  assert.deepEqual(selectRows([go, node], { lane: "inbound", scenario: "chat-text-stream", nativeBackend: "openai-responses", client: "openai-node" }), [node]);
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

const request: RequestSnapshot = {
  method: "POST", path: "/v1/responses", headers: {},
  body: { model: "gpt-4.1", stream: true, store: false, input: [{ role: "user", content: [{ type: "input_text", text: "hello" }] }] },
};
const capture = { text: "hello", choices: 1, completed: true, finishes: ["stop"], usage: [5] };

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

test("a successful SDK capture cannot mask a wrong native request", () => {
  chatTextStream.checkOutcome(capture);
  chatTextStream.checkRequests([request]);
  assert.throws(() => chatTextStream.checkRequests([]), /native request count/);
  assert.throws(() => chatTextStream.checkRequests([request, request]), /native request count/);
  assert.throws(() => chatTextStream.checkRequests([{ ...request, path: "/v1/chat/completions" }]), /native path/);
  assert.throws(() => chatTextStream.checkRequests([{ ...request, body: { ...request.body as object, store: true } }]), /storage flag/);
});

test("correct text cannot mask missing or duplicate terminal reasons", () => {
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, finishes: [] }), /terminal reason/);
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, finishes: ["stop", "stop"] }), /terminal reason/);
  assert.throws(() => chatTextStream.checkOutcome({ ...capture, completed: false }), /completed iteration/);
});

test("a second native request with an incomplete body cannot pass the inbound oracle", async () => {
  const replay = await startReplayServer("openai");
  const session = replay.activate(go.id, chatTextStream.fixture());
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
  chatTextStream.checkRequests(session.requests);
  assert.throws(() => checkInboundRequests(chatTextStream, session), /captured 1 of 2 native requests/);
});

test("replay reports fixture consumption, extra captures, and out-of-row requests separately", async () => {
  const replay = await startReplayServer("openai");
  const fixture = chatTextStream.fixture();
  const post = async () => {
    const response = await fetch(replay.url + request.path, { method: "POST", body: JSON.stringify(request.body) });
    await response.text();
    return response.status;
  };
  try {
    const missing = replay.activate(go.id, fixture);
    replay.deactivate();
    assert.throws(() => checkInboundRequests(chatTextStream, missing), /consumed 0 of 1 inputs/);

    const extra = replay.activate(node.id, fixture);
    assert.equal(await post(), 200);
    assert.equal(await post(), 500);
    replay.deactivate();
    assert.equal(extra.requestCount, 2);
    assert.equal(extra.requests.length, 2);
    assert.throws(() => checkInboundRequests(chatTextStream, extra), /received an extra request/);
    assert.equal(await post(), 409);
  } finally {
    await replay.close();
  }
  assert.equal(replay.stray.length, 1);
  assert.match(replay.stray[0], /outside its row/);
});

test("synthetic replay checks the credential before redacting the request snapshot", async () => {
  const replay = await startReplayServer("openai", undefined, request => chatTextStream.checkHeaders(request.headers, "backend-test-key"));
  try {
    const session = replay.activate(go.id, chatTextStream.fixture());
    const bad = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer inbound-test-key" }, body: JSON.stringify(request.body),
    });
    assert.equal(bad.status, 400);
    await bad.text();
    assert.match(session.errors[0], /backend bearer credential/);
    assert.equal(session.requestCount, 1);
    assert.deepEqual(session.requests, []);
    assert.doesNotMatch(JSON.stringify(session), /(?:inbound|backend)-test-key/);
    replay.deactivate();

    const fresh = replay.activate(node.id, chatTextStream.fixture());
    const bodyJSON = JSON.stringify(request.body, null, 2) + "\n";
    const good = await fetch(replay.url + request.path, {
      method: request.method, headers: { authorization: "Bearer backend-test-key" }, body: bodyJSON,
    });
    assert.equal(good.status, 200);
    assert.match(await good.text(), /event: response.completed/);
    assert.deepEqual(fresh.errors, []);
    chatTextStream.checkRequests(fresh.requests);
    assert.equal(fresh.requests[0].bodyJSON, bodyJSON);
    assert.doesNotMatch(JSON.stringify(fresh), /backend-test-key/);
  } finally {
    replay.deactivate();
    await replay.close();
  }
});
