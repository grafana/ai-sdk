import assert from "node:assert/strict";
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { isDeepStrictEqual, parseArgs } from "node:util";
import { z } from "zod";
import { discoverGatewayInventory, runGatewayConformance } from "./gateway-conformance.mts";
import { inventoryErrors, reconcile } from "./gateway-matrix.mts";
import { candidateSource, readInventory, requiredFilter, runResponsesCI, verifyPublishedResponsesEvidence, type Candidate } from "./gateway-responses-ci.mts";
import { terminalRows } from "./gateway-responses-terminal-cases.mts";
import { command } from "./gateway-runtime.mts";
import { median, phaseDuration, positiveMilliseconds, readJSON, record } from "./gateway-shard-timings.mts";

const tools = import.meta.dirname;
const root = dirname(tools);
const repository = resolve(root, "../..");
const maxShards = 256;
const defaultTargetMs = 75_000;
const costs = { providerwire: 650, inbound: 2500, responses: 2500, terminal: 500 };
const reportName = "shard-report.json";
const responsesName = "responses.json";

interface RequiredRow {
  id: string;
  kind: keyof typeof costs;
}

const candidateShape = z.strictObject({ revision: z.string(), runID: z.string(), attempt: z.string(), event: z.string() });
const resultShape = z.strictObject({ id: z.string(), outcome: z.enum(["passed", "failed", "not-executed"]), invoked: z.boolean() });
const reportShape = z.strictObject({
  version: z.literal(1), candidate: candidateShape, shard: z.strictObject({ index: z.int().positive(), count: z.int().positive() }),
  rows: z.array(resultShape), errors: z.array(z.string()), durationsMs: z.unknown().optional(),
});
type Result = z.infer<typeof resultShape>;
type ShardReport = z.infer<typeof reportShape>;

function assertInventory(rows: readonly { id: string }[]) {
  const errors = inventoryErrors(rows);
  assert.equal(errors.length, 0, errors.join("; "));
}

export function discoverRequiredReplay() {
  const gateway = join(repository, "ai-gateway");
  const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
  const ordinary = discoverGatewayInventory(root, gateway, deps, {}).rows;
  const registered = readInventory();
  const runnable = discoverGatewayInventory(root, gateway, deps, requiredFilter).rows;
  assertInventory(runnable);
  assert.deepEqual(new Set(runnable.map(row => row.id)), new Set(registered.map(row => row.id)), "required Responses registration differs from the runner");
  const rows: RequiredRow[] = [
    ...ordinary.map(({ id, lane }) => ({ id, kind: lane })),
    ...registered.map(({ id }) => ({ id, kind: "responses" as const })),
    ...terminalRows.map(({ id }) => ({ id, kind: "terminal" as const })),
  ];
  assertInventory(rows);
  return { rows, registered };
}

export function weightRows(rows: readonly RequiredRow[], timings: Record<string, unknown>) {
  const byFamily = new Map<string, number[]>();
  const byClient = new Map<string, number[]>();
  const clientKey = (row: RequiredRow) => `${row.kind}/${row.id.split("/").at(-1)}`;
  for (const row of rows) {
    const duration = timings[row.id];
    if (!positiveMilliseconds(duration)) continue;
    for (const [group, key] of [[byFamily, row.kind], [byClient, clientKey(row)]] as const) {
      const values = group.get(key) ?? [];
      values.push(duration);
      group.set(key, values);
    }
  }
  const familyMedians = new Map([...byFamily].map(([key, values]) => [key, median(values)]));
  const clientMedians = new Map([...byClient].map(([key, values]) => [key, median(values)]));
  return rows.map(row => {
    const duration = timings[row.id];
    const deadline = row.kind === "terminal" && row.id.startsWith("responses-terminal/route-deadline/");
    const weight = positiveMilliseconds(duration) ? duration : deadline ? 11_000 :
      clientMedians.get(clientKey(row)) ?? familyMedians.get(row.kind) ?? costs[row.kind];
    return { ...row, weight };
  });
}

export function planShards<T extends { id: string; weight: number }>(rows: readonly T[], count: number) {
  assertInventory(rows);
  assert.ok(Number.isSafeInteger(count) && count > 0 && count <= Math.min(maxShards, rows.length), "invalid shard count");
  const shards = Array.from({ length: count }, () => ({ rows: [] as T[], estimatedMs: 0 }));
  for (const row of rows.toSorted((a, b) => b.weight - a.weight || (a.id < b.id ? -1 : 1))) {
    const shard = shards.reduce((least, next) => next.estimatedMs < least.estimatedMs ? next : least);
    shard.rows.push(row);
    shard.estimatedMs += row.weight;
  }
  return shards;
}

type Plan = ReturnType<typeof planShards<RequiredRow & { weight: number }>>;

function weightedInventory(rows: RequiredRow[]) {
  return weightRows(rows, record(readJSON(join(tools, "gateway-shard-weights.json"))));
}

function parseShard(value: string) {
  const match = /^([1-9]\d*)\/([1-9]\d*)$/.exec(value);
  assert.ok(match, "shard must be i/N (1-based)");
  const [index, count] = match.slice(1).map(Number);
  assert.ok(index <= count, "shard index exceeds shard count");
  return { index, count };
}

async function candidate(signal: AbortSignal, runID?: string): Promise<Candidate> {
  const revision = (await command("git", ["rev-parse", "HEAD"], { cwd: repository, signal })).trim();
  const status = (await command("git", ["--no-optional-locks", "status", "--porcelain", "--untracked-files=all"], { cwd: repository, signal })).trim();
  assert.equal(status, "", "required replay needs a clean checkout");
  if (process.env.GITHUB_ACTIONS !== "true") {
    assert.ok(runID && /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/.test(runID), "provide a unique --run-id for this local shard run");
    return { revision, runID, attempt: "1", event: "local" };
  }
  assert.equal(runID, undefined, "CI does not accept an override of the run ID");
  const source = candidateSource(process.env);
  assert.equal(source.revision, revision, "checkout revision differs from the CI candidate");
  return source;
}

function writeReport(path: string, value: unknown) {
  writeFileSync(path, JSON.stringify(value, null, 2) + "\n", { flag: "wx" });
}

export async function runShardCLI(args: string[], signal: AbortSignal) {
  const { values } = parseArgs({ args, options: {
    shard: { type: "string" }, output: { type: "string" }, "run-id": { type: "string" }, "plugin-dir": { type: "string" },
    "grafana-image": { type: "string" }, "grafana-platform": { type: "string" },
  } });
  assert.ok(values.shard && values.output, "--shard and a new --output directory are required");
  const shard = parseShard(values.shard);
  const inventory = discoverRequiredReplay();
  const { rows } = planShards(weightedInventory(inventory.rows), shard.count)[shard.index - 1];
  const caller = process.env.MISE_ORIGINAL_CWD ?? process.env.INIT_CWD ?? process.cwd();
  const output = resolve(caller, values.output);
  const source = await candidate(signal, values["run-id"]);
  mkdirSync(output);
  const durationsMs: Record<string, number> = {};
  const report: ShardReport = { version: 1, candidate: source, shard, rows: [], errors: [], durationsMs };
  try {
    for (const lane of ["providerwire", "inbound"] as const) {
      const assigned = rows.filter(row => row.kind === lane);
      if (!assigned.length || signal.aborted) continue;
      try {
        const options = ["--lane", lane, "--output", join(output, lane)];
        for (const option of ["plugin-dir", "grafana-image", "grafana-platform"] as const) {
          const value = values[option];
          if (value !== undefined) options.push(`--${option}`, value);
        }
        const result = await runGatewayConformance(options, signal, { rowIDs: assigned.map(row => row.id) });
        const { candidate: checkout, laneEvidence } = result.report;
        if (checkout.revision !== source.revision || checkout.checkoutStatus !== "") report.errors.push(`${lane} replay did not run from the clean candidate`);
        if (!result.passed) report.errors.push(`${lane} replay failed; see lane diagnostics`);
        if (result.passed && lane === "providerwire" && source.event !== "local" &&
            record(record(laneEvidence.providerwire).plugin).revisionVerified !== true) {
          report.errors.push("packaged replay did not use a verified candidate plugin");
        }
        for (const { id, outcome, invoked, artifact } of result.report.rows) {
          report.rows.push({ id, outcome, invoked });
          if (outcome !== "passed" || !artifact) continue;
          const duration = phaseDuration(readJSON(join(result.output, artifact)));
          if (duration !== undefined) durationsMs[id] = duration;
        }
      } catch (error) {
        report.errors.push(`${lane} replay: ${String(error)}`);
      }
    }
    const ids = new Set(rows.map(row => row.id));
    const selected = { rows: inventory.registered.filter(row => ids.has(row.id)), terminals: terminalRows.filter(row => ids.has(row.id)) };
    if (!signal.aborted && (selected.rows.length || selected.terminals.length)) {
      try {
        const responsesSignal = AbortSignal.any([signal, AbortSignal.timeout(12 * 60_000)]);
        const { proof, durationsMs: durations } = await runResponsesCI(join(output, responsesName), responsesSignal, { candidate: source, selected });
        report.rows.push(...(proof.rows ?? []).map(({ id, outcome, invoked }) => ({ id, outcome, invoked })));
        for (const terminal of proof.terminals.rows) {
          report.rows.push({ id: terminal.id, outcome: terminal.passed ? "passed" : "failed", invoked: terminal.exchanges.every(exchange => exchange.invoked === true) });
        }
        Object.assign(durationsMs, durations);
      } catch (error) {
        report.errors.push(`Responses replay: ${String(error)}`);
      }
    }
  } finally {
    if (signal.aborted) report.errors.push("shard canceled");
    report.errors.push(...reconcile(rows, report.rows));
    writeReport(join(output, reportName), report);
  }
  const passed = report.errors.length === 0 && report.rows.every(row => row.outcome === "passed");
  console.log(`Shard ${shard.index}/${shard.count}: ${report.rows.filter(row => row.outcome === "passed").length}/${rows.length} rows passed (${join(output, reportName)})`);
  return { passed };
}

function checkResponsesProof(shard: Plan[number], candidate: Candidate, raw: unknown) {
  const success = new Set(shard.rows.filter(row => row.kind === "responses").map(row => row.id));
  const terminals = new Set(shard.rows.filter(row => row.kind === "terminal").map(row => row.id));
  if (!success.size && !terminals.size) return raw === undefined ? [] : ["unexpected Responses evidence"];
  try { verifyPublishedResponsesEvidence(raw, candidate, success, terminals); }
  catch (error) { return [String(error)]; }
  return [];
}

export function mergeShardReports(plan: Plan, source: Candidate, inputs: readonly { report: unknown; responses?: unknown }[]) {
  const errors: string[] = [];
  const rows: Result[] = [];
  const seen = new Set<number>();
  for (const [index, input] of inputs.entries()) {
    const parsed = reportShape.safeParse(input.report);
    if (!parsed.success) {
      errors.push(`invalid shard report ${index + 1}`);
      continue;
    }
    const report = parsed.data;
    const label = `shard ${report.shard.index}/${report.shard.count}`;
    const shard = plan[report.shard.index - 1];
    if (report.shard.count !== plan.length || !shard || !isDeepStrictEqual(report.candidate, source)) {
      errors.push(`${label}: wrong shard plan or candidate run`);
      continue;
    }
    if (seen.has(report.shard.index)) errors.push(`${label}: duplicate report`);
    seen.add(report.shard.index);
    rows.push(...report.rows);
    for (const error of [...report.errors, ...reconcile(shard.rows, report.rows), ...checkResponsesProof(shard, source, input.responses)]) {
      errors.push(`${label}: ${error}`);
    }
  }
  for (let index = 1; index <= plan.length; index++) {
    if (!seen.has(index)) errors.push(`missing report for shard ${index}/${plan.length}`);
  }
  errors.push(...reconcile(plan.flatMap(shard => shard.rows), rows));
  for (const row of rows) if (row.outcome !== "passed") errors.push(`${row.outcome}: ${row.id}`);
  return { version: 1, candidate: source, shards: plan.length, rows, errors, passed: errors.length === 0 };
}

function readInput(path: string, file: string, errors: string[], optional = false) {
  try { return readJSON(join(path, file)); }
  catch (error) {
    if (!(optional && (error as NodeJS.ErrnoException).code === "ENOENT")) errors.push(`cannot read ${file} in ${path}`);
  }
}

async function main([mode, ...args]: string[]) {
  const { rows } = discoverRequiredReplay();
  const weighted = weightedInventory(rows);
  if (mode === "plan") {
    const { values } = parseArgs({ args, options: { "target-ms": { type: "string" } } });
    const target = Number(values["target-ms"] ?? defaultTargetMs);
    assert.ok(Number.isSafeInteger(target) && target > 0, "target duration must be positive integer milliseconds");
    const count = Math.min(maxShards, rows.length, Math.ceil(weighted.reduce((sum, row) => sum + row.weight, 0) / target));
    const plan = planShards(weighted, count);
    console.log(JSON.stringify({ count, shards: plan.map(({ estimatedMs, rows }, i) => ({ shard: `${i + 1}/${count}`, estimatedMs, rows: rows.length })) }));
  } else if (mode === "merge") {
    const { values } = parseArgs({ args, options: {
      shards: { type: "string" }, reports: { type: "string" }, output: { type: "string" }, "run-id": { type: "string" },
    } });
    const { shards, reports, output } = values;
    assert.ok(shards && reports && output, "merge requires --shards, --reports and --output");
    const plan = planShards(weighted, Number(shards));
    const source = await candidate(AbortSignal.timeout(10_000), values["run-id"]);
    const errors: string[] = [];
    const inputs = readdirSync(reports, { withFileTypes: true }).flatMap(entry => {
      if (!entry.isDirectory()) {
        errors.push(`unexpected report entry ${entry.name}`);
        return [];
      }
      const path = join(reports, entry.name);
      return [{ report: readInput(path, reportName, errors), responses: readInput(path, responsesName, errors, true) }];
    });
    const merged = mergeShardReports(plan, source, inputs);
    merged.errors.push(...errors);
    merged.passed &&= !errors.length;
    writeReport(output, merged);
    console.log(`Replayed ${merged.rows.filter(row => row.outcome === "passed").length}/${rows.length} required rows across ${plan.length} shards.`);
    if (!merged.passed) {
      for (const error of merged.errors) console.error(error);
      process.exitCode = 1;
    }
  } else throw new Error("expected plan or merge");
}

if (import.meta.main) {
  main(process.argv.slice(2)).catch(error => { console.error(error); process.exitCode = 1; });
}
