import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { once } from "node:events";
import { appendFileSync, copyFileSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { request as postRequest } from "node:http";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { performance } from "node:perf_hooks";
import { checkResults, scope, selectRows, selector, type Result } from "./gateway-conformance-report.mts";
import { buildModuleEvidence, captureInboundDriver, checkInboundRequests, closeInboundResources, compareInboundEvidence, compareMessagesInboundEvidence, inboundInventory } from "./gateway-inbound.mts";
import { addRowErrors, runMatrix, type RowTimings } from "./gateway-matrix.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { loadMessagesCase, loadMessagesExpectation } from "./gateway-messages-fixtures.mts";
import { command } from "./gateway-runtime.mts";
import { chatAPI, chatExpectedFile, checkBackendBearer, checkChatCapture, discoverChatCases, loadChatCase, loadChatExpectation } from "./gateway-inbound-scenarios.mts";
import { generateChatExpectation } from "./gateway-generate-inbound.mts";
import { acquisitionMetadataFile, digest } from "./official-profile.mts";
import { startReplayServer } from "./replay.mts";
const root = resolve(import.meta.dirname, "../testdata/inbound");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const pins = { "openai-go": "go-test-pin", "openai-node": deps.openai, "anthropic-go": "go-test-pin", "anthropic-node": deps["@anthropic-ai/sdk"] };
const [go, node] = inboundInventory(root, pins).filter(row => row.scenario === "openai-compatible/recorded/chat-text");
const recording = loadChatCase(go.tc, pins["openai-node"]);
const { nativeRequest: request, capture } = loadChatExpectation(recording, pins["openai-node"]);
assert.ok(!Array.isArray(request) && !Array.isArray(capture));

test("saved customer-key inventory covers unary and streaming with both SDKs", () => {
  const rows = inboundInventory(root, pins).filter(row => row.catalog === "customer-key");
  assert.deepEqual(rows.map(row => [row.scenario, row.driver]), [
    ...["chat-text", "chat-unary-history"].flatMap(name => ["openai-go", "openai-node"].map(driver => [`openai-compatible/recorded/${name}`, driver])),
    ...["messages-text", "messages-unary-history"].flatMap(name => ["anthropic-go", "anthropic-node"].map(driver => [`anthropic/recorded/${name}`, driver])),
  ]);
  assert.ok(rows.every(row => row.id.endsWith("/customer-key") && !row.nativeFieldCases));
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

test("a combined checkpoint write failure retains final selected-row accounting", () => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-checkpoint-"));
  try {
    writeFileSync(join(directory, "bash"), "#!/bin/sh\nexit 23\n", { mode: 0o700 });
    const checkpoint = join(directory, "checkpoint.json");
    const probe = join(directory, "probe.mjs");
    const output = join(directory, "results");
    writeFileSync(probe, `
      import fs from "node:fs";
      import { syncBuiltinESMExports } from "node:module";
      const rename = fs.renameSync;
      let injected = false;
      fs.renameSync = (from, to) => {
        if (!injected && to.endsWith("/report.json")) {
          injected = true;
          fs.copyFileSync(from, ${JSON.stringify(checkpoint)});
          throw new Error("injected checkpoint write failure");
        }
        rename(from, to);
      };
      syncBuiltinESMExports();
    `);
    const execution = spawnSync(process.execPath, ["--import", "tsx", "--import", probe,
      join(import.meta.dirname, "gateway-conformance.mts"), "--lane", "inbound", "--output", output], {
      cwd: import.meta.dirname, encoding: "utf8", timeout: 10_000, env: { ...process.env, PATH: `${directory}:${process.env.PATH}` },
    });
    assert.ifError(execution.error);
    assert.equal(execution.status, 1, execution.stderr);
    const progress = JSON.parse(readFileSync(checkpoint, "utf8"));
    assert.equal(progress.rows.length, 1);
    assert.ok(progress.errors.includes("runner did not complete"));
    const [reportDir] = readdirSync(output);
    const final = JSON.parse(readFileSync(join(output, reportDir, "report.json"), "utf8"));
    assert.ok(final.expectedRows.length >= 2);
    assert.deepEqual(final.rows.map((row: Result) => row.id), final.expectedRows);
    assert.ok(final.rows.every((row: Result) => !row.invoked && row.outcome === "not-executed"));
    const recordFailure = /recording result.*injected checkpoint write failure/;
    assert.match(final.errors.join("\n"), recordFailure);
    for (const row of final.rows.slice(1) as Result[]) assert.match(row.errors.join("\n"), recordFailure);
    assert.doesNotMatch(final.errors.join("\n"), /missing result:|runner did not complete/);
    assert.ok(!readdirSync(join(output, reportDir)).some(name => name.startsWith(".writing-")));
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

test("the shared executor distinguishes an unspawned Chat driver from a silent driver", async () => {
  const rows = [
    { ...go, file: "missing-gateway-test-driver-executable", args: [] },
    { ...node, file: process.execPath, args: ["-e", ""] },
  ];
  const signal = new AbortController().signal;
  const result = await runMatrix(rows, {
    signal, stage: "client-invocation",
    attempt: async (row, execution) => { await captureInboundDriver(execution, row.file, row.args, { signal }); },
  });
  assert.deepEqual(result.errors, []);
  assert.deepEqual(result.rows.map(row => [row.id, row.invoked, row.outcome, row.stage]), [
    [go.id, false, "not-executed", "client-invocation"],
    [node.id, true, "failed", "client-invocation"],
  ]);
  assert.match(result.rows[0].errors.join(), /ENOENT/);
  assert.ok(result.rows[1].errors.length);
});

test("inbound keeps host and replay close times separate after a client failure", async t => {
  let now = 0;
  t.mock.method(performance, "now", () => now);
  const execution = { stage: "client-invocation" as const, errors: ["SDK failed"] };
  const timings: RowTimings = {};
  const visited: string[] = [];
  const host = { close: async () => {
    visited.push("host");
    now += 41;
    throw new Error("host close failed");
  } };
  const replay = {
    stray: ["late request"],
    deactivate: () => { visited.push("deactivate"); now += 2; },
    close: async () => { visited.push("replay"); now += 3; },
  };
  assert.deepEqual(await closeInboundResources(execution, timings, host, replay), ["Error: host close failed"]);
  assert.deepEqual(visited, ["host", "deactivate", "replay"]);
  assert.deepEqual(timings, { hostTeardownMs: 41, replayTeardownMs: 5 });
  assert.deepEqual(execution, { stage: "client-invocation", errors: ["SDK failed", "late request"] });

  const unavailable: RowTimings = {};
  assert.deepEqual(await closeInboundResources(execution, unavailable, undefined, undefined), []);
  assert.deepEqual(unavailable, {});

  const replayOnly: RowTimings = {};
  await closeInboundResources(execution, replayOnly, undefined, { ...replay, deactivate: () => {}, close: async () => {} });
  assert.deepEqual(replayOnly, { replayTeardownMs: 0 });
});

test("recorded case discovery and direct generation do not require case code or a golden", async () => {
  const directory = mkdtempSync(join(tmpdir(), "recorded-chat-probe-"));
  try {
    const fixture = join(directory, "openai-compatible", "recorded", "additional");
    mkdirSync(fixture, { recursive: true });
    const [tc] = discoverChatCases(directory);
    assert.deepEqual(inboundInventory(directory, pins).map(row => row.scenario), [tc.name, tc.name]);
    assert.throws(() => loadChatCase(tc, pins["openai-node"]), /no replay inputs/);
    copyFileSync(join(recording.tc.dir, "config.yaml"), join(fixture, "config.yaml"));
    assert.throws(() => loadChatCase(tc, pins["openai-node"]), /no replay inputs/);
    for (const file of Object.keys(recording.inputs).filter(file => file !== "config.yaml")) {
      copyFileSync(join(recording.tc.dir, file), join(fixture, file));
    }
    const copied = loadChatCase(tc, pins["openai-node"]);
    assert.throws(() => loadChatExpectation(copied, pins["openai-node"]), /expected-inbound-chat/);
    const generated = await generateChatExpectation(copied, pins["openai-node"], AbortSignal.timeout(10_000));
    assert.deepEqual(generated.capture, capture);
    writeFileSync(join(fixture, chatExpectedFile), JSON.stringify(generated));
    assert.deepEqual(loadChatExpectation(copied, pins["openai-node"]), generated);
    assert.throws(() => loadChatExpectation(copied, "wrong-pin"), /stale Chat reference SDK/);
    const altered = structuredClone(generated);
    assert.ok(!Array.isArray(altered.capture));
    altered.capture.choices[0].text += " changed";
    writeFileSync(join(fixture, chatExpectedFile), JSON.stringify(altered));
    assert.throws(() => loadChatExpectation(copied, pins["openai-node"]), /differs from the acquired SDK result/);
    appendFileSync(join(fixture, "config.yaml"), "\n");
    assert.throws(() => loadChatExpectation(loadChatCase(tc, pins["openai-node"]), pins["openai-node"]), /did not match their provenance/);
    assert.throws(() => inboundInventory(directory, { ...pins, "openai-go": "" }), /missing pin/);
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
});

test("raw Chat replay requires the same literal SSE terminator as acquisition", () => {
  const dir = mkdtempSync(join(tmpdir(), "raw-chat-admission-"));
  try {
    const legacy = discoverChatCases(root).find(tc => tc.name === "openai-compatible/recorded/chat-text");
    assert.ok(legacy, "the original Chat acquisition is required for this framing test");
    const tc = { ...legacy, dir };
    const provenance = JSON.parse(readFileSync(join(legacy.dir, acquisitionMetadataFile), "utf8"));
    delete provenance.inputs["input.chunks.txt"];
    for (const file of Object.keys(provenance.inputs)) copyFileSync(join(legacy.dir, file), join(dir, file));
    const body = loadChatCase(legacy, pins["openai-node"]).fixture.responses[0];
    const sentinel = "data: [DONE]\n\n";
    for (const [suffix, failure] of [
      [sentinel, undefined], ["", /terminal Chat SSE sentinel/], ['data: "[DONE]"\n\n', /terminal Chat SSE sentinel/],
      ["data: null\n\n" + sentinel, /expected Chat SSE object/],
    ] as const) {
      const raw = Buffer.concat([body, Buffer.from(suffix)]);
      writeFileSync(join(dir, "input.sse"), raw);
      provenance.inputs["input.sse"] = digest(raw);
      writeFileSync(join(dir, acquisitionMetadataFile), JSON.stringify(provenance));
      const load = () => loadChatCase(tc, pins["openai-node"]);
      if (failure) assert.throws(load, failure);
      else assert.deepEqual(load().fixture.responses, [raw]);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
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

test("inbound native and SDK diagnostics are independent and retain the first failure", () => {
  const expected = loadChatExpectation(recording, pins["openai-node"]);
  const prior = { stage: "client-invocation" as const, errors: ["driver interrupted"] };
  const nativeFailure = { requestCount: 1, requests: [], errors: ["wrong backend credential"] };
  compareInboundEvidence(prior, expected, recording.config, nativeFailure, { ...capture, completed: false });
  assert.equal(prior.stage, "client-invocation");
  assert.equal(prior.errors[0], "driver interrupted");
  assert.match(prior.errors[1], /wrong backend credential/);
  assert.match(prior.errors[2], /SDK did not complete/);
});

test("a failed second Messages SDK turn retains the first capture and both diagnostic paths", async t => {
  const name = "anthropic/recorded/messages-parallel-results";
  const recording = loadMessagesCase({ name, dir: join(root, name), provider: "anthropic" }, pins["anthropic-node"]);
  const expected = loadMessagesExpectation(recording, pins["anthropic-node"]);
  assert.ok(Array.isArray(expected.capture) && Array.isArray(recording.nativeRequest));
  const first = expected.capture[0];
  const execution = { stage: "client-invocation" as const, invoked: false, errors: [] as string[] };
  const turns: unknown[] = [];
  const timings: RowTimings = {};
  let now = 0;
  t.mock.method(performance, "now", () => now += 7);
  let launches = 0;
  await assert.rejects(runMessagesExchanges(recording.config, recording.request, async () => {
    const stdout = launches++ === 0 ? JSON.stringify(first) : "invalid JSON";
    return captureInboundDriver(execution, process.execPath, ["-e", "console.log(process.argv[1])", stdout], { signal: t.signal, timings }, turns);
  }), error => {
    assert.ok(error instanceof SyntaxError);
    addRowErrors(execution, "client-invocation", [String(error)]);
    return true;
  });
  assert.equal(launches, 2);
  assert.equal(execution.invoked, true);
  assert.deepEqual(turns, [first]);
  assert.deepEqual(timings, { sdkChildMs: 14 });

  const native = recording.nativeRequest[0];
  compareMessagesInboundEvidence(execution, recording, {
    requestCount: 1, requests: [{ ...native, bodyJSON: JSON.stringify(native.body) }], errors: [],
  }, turns, "/namespace");
  assert.equal(execution.stage, "client-invocation");
  assert.match(execution.errors[0], /SyntaxError/);
  assert.match(execution.errors[1], /native request count differs/);
  assert.match(execution.errors[2], /SDK observations differ from declared exchange count/);
});

test("authentic parallel Chat replay rejects a mismatched result ID even when the SDK capture matches", () => {
  const row = inboundInventory(root, pins).find(row => row.scenario === "openai-compatible/recorded/chat-parallel-results");
  assert.ok(row);
  const recording = loadChatCase(row.tc, pins["openai-node"]);
  const expected = loadChatExpectation(recording, pins["openai-node"]);
  assert.ok(Array.isArray(expected.nativeRequest) && expected.nativeRequest.length === 2);
  assert.deepEqual(expected.capture, recording.observedSDK);
  const requests = expected.nativeRequest.map(request => ({ ...structuredClone(request), bodyJSON: JSON.stringify(request.body) }));
  const session = { requestCount: requests.length, requests, errors: [] };
  checkInboundRequests(expected.nativeRequest, session);
  const history = (requests[1].body as { messages: { role: string; tool_call_id?: string }[] }).messages;
  const results = history.filter(message => message.role === "tool");
  assert.equal(results.length, 2);
  results[0].tool_call_id = results[1].tool_call_id;
  assert.throws(() => checkInboundRequests(expected.nativeRequest, session), /differs from direct SDK/);
});

test("correct text cannot mask missing or duplicate terminal reasons", () => {
  assert.throws(() => checkChatCapture({ ...capture, finishes: [] }), /terminal choice/);
  assert.throws(() => checkChatCapture({ ...capture, finishes: [...capture.finishes, ...capture.finishes] }), /terminal choice/);
  assert.throws(() => checkChatCapture({ ...capture, completed: false }), /did not complete/);
  assert.throws(() => checkChatCapture({ ...capture, usage: [{ ...capture.usage[0], total: 99 }] }), /invalid Chat usage/);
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
