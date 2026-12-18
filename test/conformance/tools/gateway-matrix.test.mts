import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { performance } from "node:perf_hooks";
import { test } from "node:test";
import { runProviderWire } from "./gateway.mts";
import { balanceReplayLanes } from "./gateway-lanes.mts";
import { addRowErrors, discoverMatrix, invokeClient, parseComparisonErrors, reconcile, rowID, runMatrix, type RowResult, type RowTimings, type Stage } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";

test("matrix discovers all providers and categories without a capabilities list", () => {
  const root = mkdtempSync(join(tmpdir(), "gateway-inventory-"));
  try {
    for (const name of ["anthropic/recorded/text", "future/upstream/new", "ui/core/text"]) {
      const dir = join(root, name);
      mkdirSync(dir, { recursive: true });
      writeFileSync(join(dir, "config.yaml"), "model: test\n");
    }
    const matrix = discoverMatrix(root);
    assert.equal(matrix.rows.length, 4);
    assert.equal(new Set(matrix.rows.map(row => row.id)).size, 4);
    assert.deepEqual(matrix.rows.map(row => row.client), ["typescript", "go", "typescript", "go"]);
    assert.equal(matrix.scope, "full");
    const selected = discoverMatrix(root, { scenario: "future", client: "go" });
    assert.equal(selected.scope, "filtered");
    assert.equal(selected.rows.length, 1);
    assert.equal(selected.rows[0].id, "future/upstream/new/go");
    assert.throws(() => discoverMatrix(root, { scenario: "missing" }), /no fixtures/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("registered gateway matrix includes newly routable and still unsupported capabilities for both clients", () => {
  const root = resolve(import.meta.dirname, "..");
  const { rows } = discoverMatrix(root);
  for (const [name, pattern] of [
    ["openai/recorded/simple-text", /headers:/],
    ["openai/upstream/compaction", /providerOptions:/],
    ["anthropic/upstream/code-execution-file-upload", /type: file/],
    ["bedrock/upstream/text", /model:/],
  ] as const) {
    assert.match(readFileSync(join(root, name, "config.yaml"), "utf8"), pattern);
    assert.deepEqual(rows.filter(row => row.name === name).map(row => row.client), ["typescript", "go"]);
  }
});

test("matrix rejects empty, missing, duplicate and foreign results", () => {
  const root = mkdtempSync(join(tmpdir(), "gateway-inventory-"));
  try {
    assert.throws(() => discoverMatrix(root), /no fixtures/);
    const dir = join(root, "p/recorded/text");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "config.yaml"), "model: test\n");
    const { rows } = discoverMatrix(root);
    const results: RowResult[] = rows.map(row => ({ ...row, outcome: "passed", stage: "comparison", invoked: true, errors: [] }));
    assert.deepEqual(reconcile(rows, results), []);
    assert.match(reconcile(rows, results.slice(1)).join(), /missing/);
    assert.match(reconcile(rows, [...results, results[0]]).join(), /duplicate/);
    assert.match(reconcile(rows, [{ ...results[0], id: "foreign" }]).join(), /unexpected/);
    assert.match(reconcile(rows, [{ ...results[0], invoked: false }, results[1]]).join(), /passed without client invocation/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("comparator output must be an array of diagnostic strings", () => {
  assert.deepEqual(parseComparisonErrors("[]"), []);
  assert.deepEqual(parseComparisonErrors('["request differs"]'), ["request differs"]);
  for (const malformed of ["{}", "null", '"[]"', "[1]", "[null]"]) {
    assert.throws(() => parseComparisonErrors(malformed), /invalid comparison output/);
  }
});

test("row summary keeps its primary failure stage and all later diagnostics", () => {
  for (const tc of [
    { cause: "provider-setup", first: "catalog rejected" },
    { cause: "execution", first: "client exited" },
    { cause: "comparison", first: "request differs from golden" },
    { cause: "harness", first: "comparator did not run" },
  ] satisfies Array<{ cause: Stage; first: string }>) {
    const row: RowResult = { id: "unit/go", name: "unit", dir: ".", provider: "bedrock", client: "go", outcome: "failed", stage: "harness", invoked: false, errors: [] };
    addRowErrors(row, "comparison", []);
    addRowErrors(row, tc.cause, [tc.first]);
    addRowErrors(row, "harness", ["replay incomplete", "log collection failed"]);
    assert.equal(row.stage, tc.cause);
    assert.deepEqual(row.errors, [tc.first, "replay incomplete", "log collection failed"]);
  }
});

test("the selected runner retains row identity and only the inner client spawn counts", async () => {
  const rows = ["no-op", "rejected", "missing", "ran", "canceled"].map(id => ({ id, identity: { scenario: id } }));
  const controller = new AbortController();
  const { rows: results, errors } = await runMatrix<typeof rows[number], Stage>(rows, {
    signal: controller.signal, stage: "harness",
    attempt: async (row, execution) => {
      if (row.id === "no-op") return;
      if (row.id === "rejected") {
        execution.outcome = "failed";
        addRowErrors(execution, "provider-setup", ["catalog rejected"]);
        return;
      }
      execution.stage = "execution";
      if (row.id === "missing") await invokeClient(execution, "missing-gateway-replay-executable", []);
      if (row.id === "ran") {
        try { await invokeClient(execution, process.execPath, ["-e", "process.exit(7)"]); }
        finally { controller.abort(); }
      }
      assert.fail("unexpected invocation");
    },
  });
  assert.deepEqual(errors, []);
  assert.deepEqual(results.map(row => row.identity), rows.map(row => row.identity));
  assert.deepEqual(results.map(row => [row.id, row.invoked, row.outcome, row.stage]), [
    ["no-op", false, "not-executed", "harness"],
    ["rejected", false, "failed", "provider-setup"],
    ["missing", false, "not-executed", "execution"],
    ["ran", true, "failed", "execution"],
    ["canceled", false, "not-executed", "harness"],
  ]);
  assert.match(results[0].errors.join(), /client never invoked/);
  assert.match(results[1].errors.join(), /catalog rejected/);
  assert.match(results[2].errors.join(), /ENOENT/);
  assert.match(results[3].errors.join(), /exited 7/);
  assert.match(results[4].errors.join(), /canceled before invocation/);
});

test("all matrix lanes receive both Go and TypeScript rows", () => {
  const { rows } = discoverMatrix(resolve(import.meta.dirname, ".."));
  const lanes = 6;
  const assignments = balanceReplayLanes(rows, lanes);
  for (const client of ["typescript", "go"]) {
    const counts = Array<number>(lanes).fill(0);
    rows.forEach((row, index) => { if (row.client === client) counts[assignments[index]]++; });
    assert.ok(Math.min(...counts) > 0, client);
    assert.ok(Math.max(...counts) - Math.min(...counts) <= 1, client);
  }
});

test("matrix reuses only the lane that finished and retains inventory order", { timeout: 5_000 }, async () => {
  const rows = Array.from({ length: 4 }, (_, index) => ({ id: String(index) }));
  const started = rows.map(() => Promise.withResolvers<void>());
  const release = rows.map(() => Promise.withResolvers<void>());
  const visited: number[] = [];
  const run = runMatrix(rows, {
    lanes: 2, assignments: [0, 1, 1, 0], stage: "harness", signal: new AbortController().signal,
    attempt: async (_row, execution, index) => {
      execution.invoked = true;
      visited.push(index);
      started[index].resolve();
      await release[index].promise;
    },
  });
  await Promise.all([started[0].promise, started[1].promise]);
  assert.deepEqual(visited, [0, 1]);
  release[1].resolve();
  await started[2].promise;
  assert.deepEqual(visited, [0, 1, 2]);
  for (const step of release) step.resolve();
  const results = await run;
  assert.deepEqual(results.errors, []);
  assert.deepEqual(results.rows.map(row => row.id), rows.map(row => row.id));
  assert.ok(results.rows.every(row => row.outcome === "passed"));
});

test("a spawned SDK child still has a duration if canceled before settling", async t => {
  const execution = { invoked: false };
  const timings: RowTimings = {};
  const controller = new AbortController();
  const clock = t.mock.method(performance, "now", () => {
    assert.equal(execution.invoked, true);
    if (!controller.signal.aborted) {
      controller.abort();
      return 0;
    }
    return 9;
  });
  await assert.rejects(invokeClient(execution, process.execPath, ["-e", "setInterval(() => {}, 1000)"], {
    signal: controller.signal, timings,
  }), /command canceled/);
  assert.equal(clock.mock.callCount(), 2);
  assert.deepEqual(timings, { sdkChildMs: 9 });
});

test("evidence failures cannot leave a passing row or skip inventory accounting", async () => {
  const rows = ["writer failed", "async writer failed", "report failed", "skipped"].map(id => ({ id }));
  const seen: string[] = [];
  const { rows: results, errors } = await runMatrix(rows, {
    signal: new AbortController().signal, stage: "harness",
    attempt: async (row, execution) => {
      seen.push(row.id);
      await invokeClient(execution, process.execPath, ["-e", ""]);
      execution.artifact = `${row.id}.json`;
      return result => {
        assert.equal(result.outcome, "passed");
        if (row.id === "writer failed") throw new Error("disk error");
        if (row.id === "async writer failed") return Promise.resolve().then(() => { throw new Error("remote disk error"); });
      };
    },
    record: async result => {
      await Promise.resolve();
      if (result.id === "report failed") throw new Error("summary unavailable");
    },
  });
  assert.deepEqual(seen, ["writer failed", "async writer failed", "report failed"]);
  assert.match(errors.join(), /recording result report failed.*summary unavailable/);
  assert.deepEqual(results.map(result => [result.outcome, result.invoked, result.artifact]), [
    ["failed", true, undefined], ["failed", true, undefined], ["passed", true, "report failed.json"], ["not-executed", false, undefined],
  ]);
  assert.match(results[0].errors.join(), /saving row evidence.*disk error/);
  assert.match(results[1].errors.join(), /saving row evidence.*remote disk error/);
  assert.match(results[3].errors.join(), /recording result report failed/);
});

test("duplicate selected IDs fail without invoking either row", async () => {
  const { rows, errors } = await runMatrix([{ id: "duplicate" }, { id: "duplicate" }], {
    signal: new AbortController().signal, stage: "harness",
    attempt: async () => assert.fail("duplicate ID reached the executor"),
  });
  assert.deepEqual(rows, []);
  assert.match(errors.join(), /duplicate inventory rows/);
});

test("the standalone report keeps unfinished rows if the first checkpoint cannot be written", async () => {
  const output = mkdtempSync(join(tmpdir(), "gateway-incomplete-report-"));
  const scenario = "anthropic/recorded/parallel-tool-calls";
  const hook = `import fs from 'node:fs'; import { syncBuiltinESMExports } from 'node:module';
    const rename = fs.renameSync;
    fs.renameSync = (source, target) => {
      if (target.endsWith('/report.json')) {
        fs.renameSync = rename; syncBuiltinESMExports();
        fs.copyFileSync(source, target + '.checkpoint');
        throw new Error('checkpoint unavailable');
      }
      return rename(source, target);
    };
    syncBuiltinESMExports();`;
  try {
    await assert.rejects(command(process.execPath, ["--import", `data:text/javascript,${encodeURIComponent(hook)}`, "--import", "tsx", "gateway.mts",
      "--plugin-dir", ".", "--grafana-image", "unused", "--scenario", scenario, "--output", output,
    ], { cwd: import.meta.dirname }), /exited 1/);
    for (const name of ["report.json.checkpoint", "report.json"]) {
      const report = JSON.parse(readFileSync(join(output, name), "utf8"));
      assert.deepEqual(report.rows.map(({ id, invoked, outcome }: RowResult) => [id, invoked, outcome]), [
        [`${scenario}/typescript`, false, "not-executed"], [`${scenario}/go`, false, "not-executed"],
      ]);
      assert.match(report.errors.join(), name.endsWith(".checkpoint") ? /runner did not complete/ : /checkpoint unavailable/);
    }
  } finally {
    rmSync(output, { recursive: true, force: true });
  }
});

test("ProviderWire accounts for the exact selected rows when startup cannot begin", async () => {
  const { rows: [row] } = discoverMatrix(resolve(import.meta.dirname, ".."), { client: "go" });
  const selected = { ...row, publicID: rowID(`providerwire/${row.name}`, row.client) };
  const signal = AbortSignal.abort(new Error("stopped before setup"));
  const seen: string[] = [];
  const result = await runProviderWire([selected], {
    pluginDirectory: ".", image: "unused", signal,
    save: () => assert.fail("setup produced unexpected evidence"), protect: () => {},
    record: row => { seen.push(row.publicID); },
  });
  assert.deepEqual(seen, [selected.publicID]);
  assert.deepEqual(result.rows.map(({ id, invoked, outcome }) => ({ id, invoked, outcome })), [{ id: row.id, invoked: false, outcome: "not-executed" }]);
  assert.match(result.errors.join(), /stopped before setup/);
});
