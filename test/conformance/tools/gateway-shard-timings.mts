import { readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";

const packedPhases = ["replayActivateMs", "sdkChildMs", "replayDeactivateMs", "comparisonMs", "dockerLogsMs"];

export function readJSON(path: string): unknown {
  return JSON.parse(readFileSync(path, "utf8"));
}

export function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

export function positiveMilliseconds(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

export function phaseDuration(value: unknown) {
  const timings = record(record(value).timings);
  if (positiveMilliseconds(timings.totalMs)) return timings.totalMs;
  const phases = packedPhases.map(phase => timings[phase]);
  if (phases.every(positiveMilliseconds)) return phases.reduce((a, b) => a + b, 0);
}

export function median(values: number[]) {
  if (!values.length) return undefined;
  const sorted = values.toSorted((a, b) => a - b);
  return Math.round((sorted[Math.floor((sorted.length - 1) / 2)] + sorted[Math.floor(sorted.length / 2)]) / 2);
}

export function summarizeTimings(artifactDirectories: string[]) {
  const samples = new Map<string, number[]>();
  function add(id: string, duration: unknown) {
    if (!positiveMilliseconds(duration)) return;
    const values = samples.get(id) ?? [];
    values.push(duration);
    samples.set(id, values);
  }
  for (const directory of artifactDirectories) {
    const reports = readdirSync(directory, { recursive: true, withFileTypes: true }).filter(entry => entry.isFile());
    const shards = reports.filter(entry => entry.name === "shard-report.json");
    if (shards.length) {
      for (const entry of shards) {
        const report = record(readJSON(join(entry.parentPath, entry.name)));
        if (report.version !== 1 || !Array.isArray(report.errors) || report.errors.length || !Array.isArray(report.rows)) continue;
        for (const item of report.rows) {
          const row = record(item);
          if (row.outcome === "passed" && row.invoked === true && typeof row.id === "string") add(row.id, record(report.durationsMs)[row.id]);
        }
      }
      continue;
    }
    for (const entry of reports.filter(entry => entry.name === "report.json")) {
      const report = record(readJSON(join(entry.parentPath, entry.name)));
      if (!Array.isArray(report.errors) || report.errors.length || !Array.isArray(report.rows)) continue;
      for (const item of report.rows) {
        const row = record(item);
        if (row.outcome !== "passed" || row.invoked !== true || typeof row.id !== "string" || typeof row.artifact !== "string") continue;
        if (/^row-\d+\.json$/.test(row.artifact) && typeof row.provider === "string") {
          add(`providerwire/${row.id}`, phaseDuration(readJSON(join(entry.parentPath, row.artifact))));
        } else if (/^inbound-\d+\.json$/.test(row.artifact) && row.id.startsWith("inbound/")) {
          add(row.id, phaseDuration(readJSON(join(entry.parentPath, row.artifact))));
        }
      }
    }
  }
  return Object.fromEntries([...samples.keys()].sort().map(id => [id, median(samples.get(id) ?? [])]));
}

if (import.meta.main) {
  const directories = process.argv.slice(2);
  if (!directories.length) throw new Error("provide one or more downloaded conformance artifact directories");
  const weights = summarizeTimings(directories.map(directory => resolve(directory)));
  if (!Object.keys(weights).length) throw new Error("no successful timed rows found in the supplied artifacts");
  console.log(JSON.stringify(weights, null, 2));
}
