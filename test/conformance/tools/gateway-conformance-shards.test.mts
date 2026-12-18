import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { discoverRequiredReplay, mergeShardReports, planShards, weightRows } from "./gateway-conformance-shards.mts";
import { command } from "./gateway-runtime.mts";
import { summarizeTimings } from "./gateway-shard-timings.mts";

const source = { revision: "1".repeat(40), runID: "765", attempt: "1", event: "merge_group" } as const;

function actualPlan(count: number) {
  const { rows } = discoverRequiredReplay();
  const timings = JSON.parse(readFileSync(join(import.meta.dirname, "gateway-shard-weights.json"), "utf8"));
  return planShards(weightRows(rows, timings), count);
}

test("required replay contains the full set of existing row identities through one plan", () => {
  const { rows, registered } = discoverRequiredReplay();
  const groups = Map.groupBy(rows, row => row.kind);
  assert.ok(groups.get("providerwire")!.length >= 332);
  assert.ok(groups.get("inbound")!.length >= 30);
  assert.deepEqual(groups.get("responses")!.map(row => row.id), registered.map(row => row.id));
  assert.ok(groups.get("terminal")!.length >= 16);
  const plan = actualPlan(5);
  assert.equal(plan.flatMap(shard => shard.rows).length, rows.length);
  assert.deepEqual(new Set(plan.flatMap(shard => shard.rows.map(row => row.id))), new Set(rows.map(row => row.id)));
});

test("planning is longest first, with stable row and shard tie breaks and no empty shard", () => {
  const input = [{ id: "c", weight: 2 }, { id: "b", weight: 5 }, { id: "a", weight: 5 }, { id: "d", weight: 1 }];
  const plan = planShards(input, 2);
  assert.deepEqual(plan.map(shard => shard.rows.map(row => row.id)), [["a", "c"], ["b", "d"]]);
  assert.deepEqual(planShards(input.toReversed(), 2), plan);
  assert.throws(() => planShards(input, 0), /invalid shard count/);
  assert.throws(() => planShards(input, 5), /invalid shard count/);
  assert.throws(() => planShards([], 1), /empty inventory/);
  assert.throws(() => planShards([...input, input[0]], 1), /duplicate inventory/);
});

test("unknown rows prefer client then family medians and no timing is an execution requirement", () => {
  const rows = [
    { id: "providerwire/known-1/go", kind: "providerwire" }, { id: "providerwire/known-2/go", kind: "providerwire" },
    { id: "providerwire/new/go", kind: "providerwire" }, { id: "providerwire/new/typescript", kind: "providerwire" },
    { id: "inbound/new/chat/openai-go", kind: "inbound" },
    { id: "responses-terminal/route-deadline/openai-go", kind: "terminal" },
  ] as const;
  const hints = { [rows[0].id]: 1000, [rows[1].id]: 1200, [rows[2].id]: -5, "providerwire/removed/go": 20_000 };
  assert.deepEqual(weightRows(rows, hints).map(row => row.weight), [1000, 1200, 1100, 1100, 2500, 11000]);
});

function reports() {
  const input = [
    { id: "providerwire/a/go", kind: "providerwire", weight: 5 }, { id: "inbound/a/responses/openai-go", kind: "responses", weight: 1 },
    { id: "responses-terminal/a/openai-node", kind: "terminal", weight: 4 },
  ] as const;
  const plan = planShards(input, 2);
  const pass = ({ id }: { id: string }) => ({ id, outcome: "passed", invoked: true });
  const inputs = plan.map(({ rows }, i) => {
    const results = rows.map(pass);
    return { report: { version: 1, candidate: { ...source, attempt: "1" }, shard: { index: i + 1, count: 2 }, rows: results, errors: [] as string[] },
      responses: i === 0 ? undefined : {
        version: 1, candidate: source, status: "passed", expectedRows: [input[1].id], rows: [pass(input[1])],
        terminals: { status: "passed", rows: [{ id: input[2].id, passed: true, exchanges: [{ invoked: true }] }] },
      } };
  });
  return { plan, inputs };
}

test("merge requires exactly the planned current-attempt execution and Responses evidence", async t => {
  const { plan, inputs } = reports();
  assert.equal(mergeShardReports(plan, source, inputs.toReversed()).passed, true);
  const cases: [string, (inputs: ReturnType<typeof reports>["inputs"]) => void, RegExp][] = [
    ["missing shard", inputs => { inputs.pop(); }, /missing report for shard 2/],
    ["duplicate shard", inputs => { inputs.push(inputs[0]); }, /duplicate report/],
    ["duplicate row", inputs => { inputs[0].report.rows.push(inputs[0].report.rows[0]); }, /duplicate result/],
    ["stray row", inputs => { inputs[0].report.rows[0].id = "foreign"; }, /unexpected result/],
    ["misassigned rows even with complete global IDs", inputs => { [inputs[0].report.rows[0], inputs[1].report.rows[0]] = [inputs[1].report.rows[0], inputs[0].report.rows[0]]; }, /unexpected result/],
    ["wrong attempt", inputs => { inputs[0].report.candidate.attempt = "2"; }, /wrong shard plan or candidate/],
    ["wrong count", inputs => { inputs[0].report.shard.count = 3; }, /wrong shard plan or candidate/],
    ["invalid report", inputs => { Reflect.set(inputs[0].report.rows[0], "invoked", "true"); }, /invalid shard report/],
    ["pass without invocation", inputs => { inputs[0].report.rows[0].invoked = false; }, /passed without client invocation/],
    ["not executed", inputs => { inputs[0].report.rows[0].outcome = "not-executed"; }, /not-executed/],
    ["failed execution", inputs => { inputs[0].report.rows[0].outcome = "failed"; }, /failed:/],
    ["runner error", inputs => { inputs[0].report.errors.push("late replay request"); }, /late replay request/],
    ["missing Responses proof", inputs => { inputs[1].responses = undefined; }, /missing or invalid required Responses evidence/],
    ["missing terminal proof row", inputs => { inputs[1].responses!.terminals.rows.pop(); }, /missing result: responses-terminal/],
    ["missing success proof row", inputs => { inputs[1].responses!.rows.pop(); }, /missing result: inbound/],
    ["terminal not invoked", inputs => { inputs[1].responses!.terminals.rows[0].exchanges[0].invoked = false; }, /missing or invalid required Responses evidence/],
    ["stray evidence", inputs => { inputs[0].responses = inputs[1].responses; }, /unexpected Responses evidence/],
  ];
  for (const [name, change, expected] of cases) {
    await t.test(name, () => {
      const { plan, inputs } = reports();
      change(inputs);
      const merged = mergeShardReports(plan, source, inputs);
      assert.equal(merged.passed, false);
      assert.match(merged.errors.join("\n"), expected);
    });
  }
});

test("the shard CLI rejects manual selectors and reports the assigned row when setup cannot run", async () => {
  const scratch = mkdtempSync(join(tmpdir(), "gateway-shards-test-"));
  const inventory = discoverRequiredReplay();
  const plan = actualPlan(Math.min(256, inventory.rows.length));
  const index = plan.findIndex(shard => shard.rows.every(row => row.kind === "providerwire"));
  assert.ok(index >= 0, "expected a shard containing only packaged rows");
  const shard = `${index + 1}/${plan.length}`;
  const args = ["--shard", shard, "--output", join(scratch, "out")];
  const call = (options: string[]) => command(process.execPath, ["--import", "tsx", "gateway-conformance.mts", ...options], { cwd: import.meta.dirname });
  try {
    await assert.rejects(call([...args, "--lane", "providerwire"]), /Unknown option '--lane'/);
    await assert.rejects(call(["--shard", "0/1", "--output", scratch]), /shard must be i\/N/);
    const selected = plan[index].rows.filter(row => row.kind === "providerwire").map(row => row.id);
    await assert.rejects(call([...args, "--grafana-image", ""]), /exited 1/);
    const report = JSON.parse(readFileSync(join(scratch, "out", "shard-report.json"), "utf8"));
    assert.deepEqual(report.shard, { index: index + 1, count: plan.length });
    assert.ok(selected.length);
    assert.deepEqual(new Set(report.rows.filter((row: { id: string }) => row.id.startsWith("providerwire/")).map((row: { id: string }) => row.id)), new Set(selected));
    assert.ok(report.errors.includes("providerwire replay failed; see lane diagnostics"));
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
});

test("timing refresh reads only actually invoked successful row samples", () => {
  const scratch = mkdtempSync(join(tmpdir(), "gateway-timings-test-"));
  try {
    const row = { id: "inbound/a/openai-go", invoked: true, outcome: "passed" };
    writeFileSync(join(scratch, "shard-report.json"), JSON.stringify({ version: 1, errors: [], rows: [row, { ...row, id: "ignored", invoked: false }], durationsMs: { [row.id]: 12, ignored: 55 } }));
    assert.deepEqual(summarizeTimings([scratch]), { [row.id]: 12 });
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
});
