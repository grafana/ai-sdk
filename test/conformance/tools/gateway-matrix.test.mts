import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { discoverMatrix, parseComparisonErrors, reconcile, type RowResult, type Stage } from "./gateway-matrix.mts";
import { addRowErrors, invokeClient, runRows, type Execution } from "./gateway-row.mts";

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
    assert.equal(selected.rows[0].provider, "future");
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

test("failed attempts do not hide later rows and aborts are unexecuted", async () => {
  const rows = ["a", "b", "c"].map(id => ({ id, name: id, dir: id, provider: "p", client: "go" as const }));
  const controller = new AbortController();
  const visited: string[] = [];
  const results: RowResult[] = [];
  await runRows(rows, { signal: controller.signal, stage: "harness" as Stage,
    async attempt(row, execution) {
      visited.push(row.id);
      if (row.id === "a") throw new Error("broken executor");
      execution.invoked = true;
      addRowErrors(execution, "comparison", ["text differs"]);
      controller.abort();
    },
    record: (row, execution) => results.push({ ...row, ...execution }),
  });
  assert.deepEqual(visited, ["a", "b"]);
  assert.deepEqual(results.map(row => row.outcome), ["not-executed", "failed", "not-executed"]);
  assert.equal(results[0].stage, "harness");
  assert.deepEqual(reconcile(rows, results), []);
});

test("row lifecycle requires client invocation and preserves it if evidence cannot be written", async () => {
  const rows = ["no-client", "unlaunchable", "unwritable", "valid"];
  const executions: Execution[] = [];
  await runRows(rows, { signal: new AbortController().signal, stage: "setup",
    async attempt(row, execution) {
      if (row === "no-client") return;
      if (row === "unlaunchable") { await invokeClient(execution, "missing-gateway-test-driver-executable", []); return; }
      await invokeClient(execution, process.execPath, ["-e", ""]);
      if (row === "unwritable") return () => { throw new Error("cannot write artifact"); };
    },
    record: (_, execution) => executions.push(execution),
  });
  assert.deepEqual(executions.map(({ outcome, invoked }) => [outcome, invoked]),
    [["not-executed", false], ["not-executed", false], ["failed", true], ["passed", true]]);
  assert.match(executions[0].errors.join(), /client never invoked/);
  assert.match(executions[1].errors.join(), /ENOENT/);
  assert.match(executions[2].errors.join(), /cannot write artifact/);
});
