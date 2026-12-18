import { existsSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { runLanes } from "./gateway-lanes.mts";
import type { TestCase } from "./common.mts";
import { command } from "./gateway-runtime.mts";

export type Client = "typescript" | "go";
export type Stage = "provider-setup" | "execution" | "comparison" | "harness";
export interface Row extends TestCase {
  id: string;
  client: Client;
}
export interface Execution<S extends string> {
  outcome: "passed" | "failed" | "not-executed";
  stage: S;
  invoked: boolean;
  errors: string[];
  artifact?: string;
}
export type RowResult = Row & Execution<Stage>;

export function rowID(name: string, client: string) {
  return `${name}/${client}`;
}

export function discoverCases(root: string): TestCase[] {
  const cases: TestCase[] = [];
  for (const provider of readdirSync(root, { withFileTypes: true })) {
    if (!provider.isDirectory() || provider.name === "ui") continue;
    for (const category of ["upstream", "recorded"]) {
      const directory = join(root, provider.name, category);
      if (!existsSync(directory)) continue;
      for (const entry of readdirSync(directory, { withFileTypes: true })) {
        const dir = join(directory, entry.name);
        if (entry.isDirectory() && existsSync(join(dir, "config.yaml"))) {
          cases.push({ name: `${provider.name}/${category}/${entry.name}`, dir, provider: provider.name });
        }
      }
    }
  }
  return cases.sort((a, b) => a.name.localeCompare(b.name));
}

export function discoverMatrix(root: string, filter: { scenario?: string; client?: Client } = {}) {
  const cases = discoverCases(root).filter(tc => !filter.scenario || tc.name.includes(filter.scenario));
  if (!cases.length) throw new Error("no fixtures matched gateway inventory");
  const clients: Client[] = filter.client ? [filter.client] : ["typescript", "go"];
  return {
    scope: filter.scenario || filter.client ? "filtered" : "full",
    filter,
    rows: cases.flatMap(tc => clients.map(client => ({ ...tc, client, id: rowID(tc.name, client) }))),
  };
}

export function parseComparisonErrors(output: string): string[] {
  const errors: unknown = JSON.parse(output);
  if (!Array.isArray(errors) || !errors.every(error => typeof error === "string")) {
    throw new Error("invalid comparison output: expected an array of strings");
  }
  return errors;
}

export function addRowErrors<S extends string>(result: Pick<Execution<S>, "errors" | "stage">, stage: NoInfer<S>, errors: readonly string[]) {
  if (!errors.length) return;
  if (!result.errors.length) result.stage = stage;
  result.errors.push(...errors);
}

export function inventoryErrors(rows: readonly { id: string }[]): string[] {
  if (!rows.length) return ["empty inventory"];
  return new Set(rows.map(row => row.id)).size === rows.length ? [] : ["duplicate inventory rows"];
}

export function reconcile(rows: readonly { id: string }[], results: readonly Pick<RowResult, "id" | "outcome" | "invoked">[]): string[] {
  const expected = new Set(rows.map(row => row.id));
  const seen = new Set<string>();
  const errors = inventoryErrors(rows);
  for (const result of results) {
    if (!expected.has(result.id)) errors.push(`unexpected result: ${result.id}`);
    if (seen.has(result.id)) errors.push(`duplicate result: ${result.id}`);
    if (result.outcome === "passed" && !result.invoked) errors.push(`passed without client invocation: ${result.id}`);
    seen.add(result.id);
  }
  for (const id of expected) if (!seen.has(id)) errors.push(`missing result: ${id}`);
  return errors;
}

export type RowTimings = Partial<Record<
  "fixtureStartupMs" | "hostStartupMs" | "clientMs" | "totalMs" | "sdkChildMs" |
  "replayActivateMs" | "replayDeactivateMs" | "comparisonMs" | "dockerLogsMs" | "hostTeardownMs" | "replayTeardownMs",
  number
>>;

export async function measurePhase<T>(timings: RowTimings, phase: keyof RowTimings, run: () => Promise<T>): Promise<T> {
  const started = performance.now();
  try { return await run(); }
  finally { timings[phase] = performance.now() - started; }
}

export function invokeClient(execution: Pick<Execution<string>, "invoked">, file: string, args: string[], {
  timings, ...options
}: Omit<NonNullable<Parameters<typeof command>[2]>, "onSpawn"> & { timings?: RowTimings } = {}) {
  options.signal?.throwIfAborted();
  let started: number | undefined;
  return command(file, args, { ...options, onSpawn: () => {
    execution.invoked = true;
    if (timings) started = performance.now();
  } }).finally(() => {
    if (timings && started !== undefined) timings.sdkChildMs = (timings.sdkChildMs ?? 0) + (performance.now() - started);
  });
}

export async function runMatrix<R extends { id: string }, S extends string>(rows: readonly R[], {
  signal, stage, attempt, record, unavailable, lanes = 1, assignments,
}: {
  signal: AbortSignal;
  lanes?: number;
  assignments?: readonly number[];
  stage: S;
  attempt: (row: R, execution: Execution<NoInfer<S>>, index: number) => Promise<((result: R & Execution<S>) => void | Promise<void>) | void>;
  record?: (result: R & Execution<NoInfer<S>>) => void | Promise<void>;
  unavailable?: () => string | undefined;
}) {
  const results: (R & Execution<S>)[] = [];
  const errors = inventoryErrors(rows);
  if (errors.length) return { rows: results, errors };
  let recordFailure: string | undefined;
  await runLanes(rows.length, lanes, async index => {
    const row = rows[index];
    const execution: Execution<S> = { stage, invoked: false, outcome: "not-executed", errors: [] };
    let save: ((result: R & Execution<S>) => void | Promise<void>) | void = undefined;
    const skip = recordFailure ?? unavailable?.() ?? (signal.aborted ? "run canceled before invocation" : undefined);
    if (skip !== undefined) execution.errors.push(skip);
    else {
      try { save = await attempt(row, execution, index); }
      catch (error) { addRowErrors(execution, execution.stage, [String(error)]); }
      if (execution.invoked) execution.outcome = execution.errors.length ? "failed" : "passed";
      else {
        if (execution.outcome !== "failed" || !execution.errors.length) execution.outcome = "not-executed";
        if (!execution.errors.length) execution.errors.push("client never invoked");
      }
    }
    if (!save) delete execution.artifact;
    const result = { ...row, ...execution };
    try { await save?.(result); }
    catch (error) {
      addRowErrors(result, stage, [`saving row evidence: ${error}`]);
      if (result.outcome === "passed") result.outcome = "failed";
      delete result.artifact;
    }
    results[index] = result;
    if (!recordFailure) {
      try { await record?.(result); }
      catch (error) {
        recordFailure = `recording result ${row.id}: ${error}`;
        errors.push(recordFailure);
      }
    }
  }, assignments);
  return { rows: results, errors: [...errors, ...reconcile(rows, results)] };
}

export function summarize(results: RowResult[]): string {
  const groups = new Map<string, RowResult[]>();
  for (const row of results) {
    const key = `${row.provider} / ${row.client}`;
    groups.set(key, [...(groups.get(key) ?? []), row]);
  }
  const lines = ["# Gateway conformance (required for merging)", "", "| Provider / client | Passed | Failed | Not executed | Invoked |", "| --- | ---: | ---: | ---: | ---: |"];
  for (const [key, rows] of groups) {
    lines.push(`| ${key} | ${rows.filter(r => r.outcome === "passed").length} | ${rows.filter(r => r.outcome === "failed").length} | ${rows.filter(r => r.outcome === "not-executed").length} | ${rows.filter(r => r.invoked).length} |`);
  }
  lines.push("", `${results.length} rows; ${results.filter(r => r.outcome === "passed").length} passed.`, "", "## Failures", "");
  for (const row of results.filter(r => r.outcome !== "passed")) {
    lines.push(`- ${row.id}: ${row.stage}; ${row.invoked ? "client invoked" : "client not invoked"}${row.artifact ? ` (evidence: \`${row.artifact}\`)` : ""}`);
  }
  return lines.join("\n") + "\n";
}
