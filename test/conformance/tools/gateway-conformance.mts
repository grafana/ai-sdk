import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { runProviderWire } from "./gateway.mts";
import { discoverMatrix, type Execution, type Row } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";
import { anthropicMessages, officialProfileRoot, openAIChat } from "./official-profile.mts";
import { inboundInventory, runInbound, type InboundRow } from "./gateway-inbound.mts";
import { responsesAPI, responsesGoModule, responsesRows } from "./gateway-responses-inbound.mts";
import { checkResults, rowResult, scope, selectRows, type Identity, type Result, type Selection } from "./gateway-conformance-report.mts";

const tools = import.meta.dirname;
const root = dirname(tools);
const repository = resolve(root, "../..");
const gateway = join(repository, "ai-gateway");
const backends: Record<string, string> = {
  openai: "openai-responses", "openai-compatible": "openai-chat-completions", anthropic: "anthropic-messages", bedrock: "bedrock-converse",
};

export function pinnedModule(contents: string, module: string) {
  const line = contents.split("\n").find(line => line.trim().startsWith(module + " v"));
  if (!line) throw new Error(`missing Go version for ${module}`);
  return line.trim().split(/\s+/)[1];
}

function cli(args: string[]) {
  const { values } = parseArgs({ args, options: {
    lane: { type: "string" }, scenario: { type: "string" }, client: { type: "string" },
    backend: { type: "string" }, row: { type: "string" }, output: { type: "string" },
    "plugin-dir": { type: "string" }, "grafana-image": { type: "string" }, "grafana-platform": { type: "string" },
  } });
  const { lane, scenario, client, backend, row } = values;
  if (lane !== undefined && lane !== "inbound" && lane !== "providerwire") throw new Error("lane must be inbound or providerwire");
  const filter: Selection = {
    ...(lane !== undefined ? { lane } : {}), ...(scenario !== undefined ? { scenario } : {}),
    ...(client !== undefined ? { client } : {}), ...(backend !== undefined ? { nativeBackend: backend } : {}),
    ...(row !== undefined ? { id: row } : {}),
  };
  return { values, filter };
}

type WireIdentity = Identity & { lane: "providerwire" };
type WireRow = Row & { identity: WireIdentity };
type WirePlan = WireIdentity & { wire: WireRow };

export function wireIdentity(row: Row, goVersion: string, nodeVersion: string): WireIdentity {
  return {
    id: `providerwire/${row.id}`, lane: "providerwire", scenario: row.name,
    client: row.client, clientVersion: row.client === "go" ? `${goVersion} (local checkout replacement)` : nodeVersion,
    inboundAPI: "providerwire-v4", nativeBackend: backends[row.provider] ?? row.provider,
    host: "grafana-container", source: row.name.includes("/upstream/") ? "upstream" : "recorded",
  };
}

function wireResult(row: WireRow & Execution<string>): Result {
  return rowResult(row.identity, {
    ...row, artifact: row.artifact ? `providerwire/${row.artifact}` : undefined,
  });
}

export function discoverGatewayInventory(root: string, gateway: string, deps: Record<string, string>, filter: Selection) {
  const includesLane = (lane: Identity["lane"]) =>
    (filter.lane === undefined || filter.lane === lane) && (filter.id === undefined || filter.id.startsWith(`${lane}/`));
  const wireRows = includesLane("providerwire") ? discoverMatrix(root).rows : [];
  const wireVersion = wireRows.length ? pinnedModule(readFileSync(join(root, "go.mod"), "utf8"), "github.com/grafana/ai-sdk/providers/grafana") : "";
  const wirePlans = wireRows.map((row): WirePlan => {
    const identity = wireIdentity(row, wireVersion, deps["@ai-sdk/gateway"]);
    return { ...identity, wire: { ...row, identity } };
  });
  const responsesSelected = filter.id?.split("/")[2] === responsesAPI ||
    (filter.lane === "inbound" && filter.nativeBackend === responsesAPI);
  const inbound = (() => {
    if (!includesLane("inbound")) return [];
    const goMod = readFileSync(join(gateway, "go.mod"), "utf8");
    return responsesSelected
      ? responsesRows(root, { "openai-go": pinnedModule(goMod, responsesGoModule), "openai-node": deps.openai })
      : inboundInventory(officialProfileRoot(root), inboundPins(goMod, deps));
  })();
  const rows = selectRows<WirePlan | InboundRow>([...wirePlans, ...inbound], filter);
  return {
    rows,
    wireRows: rows.flatMap(row => row.lane === "providerwire" ? [row.wire] : []),
    inbound: rows.filter(row => row.lane === "inbound"),
  };
}

export function inboundPins(goMod: string, deps: Record<string, string>) {
  return {
    "openai-go": pinnedModule(goMod, "github.com/openai/openai-go/v3"),
    "openai-node": deps.openai,
    "anthropic-go": pinnedModule(goMod, "github.com/anthropics/anthropic-sdk-go/v2"),
    "anthropic-node": deps["@anthropic-ai/sdk"],
  };
}

export async function runGatewayConformance(args: string[], signal: AbortSignal, { requiredResponsesTerminals = false } = {}) {
  const { values, filter } = cli(args);
  if (requiredResponsesTerminals && !(filter.lane === "inbound" && filter.nativeBackend === responsesAPI && Object.keys(filter).length === 2)) {
    throw new Error("required terminal evidence needs the full inbound Responses selection");
  }
  const baseline = parse(readFileSync(join(root, "upstream.yaml"), "utf8"));
  const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
  const { rows, wireRows, inbound } = discoverGatewayInventory(root, gateway, deps, filter);
  const caller = process.env.MISE_ORIGINAL_CWD ?? process.env.INIT_CWD ?? process.cwd();
  const outputRoot = resolve(caller, values.output ?? join(root, "gateway-results"));
  mkdirSync(outputRoot, { recursive: true });
  const output = mkdtempSync(join(outputRoot, "conformance-"));
  const secrets = new Set([repository, output]);
  const redact = (text: string) => {
    for (const secret of secrets) text = text.replaceAll(secret, "<redacted>");
    return text.replace(/eyJ[\w-]+\.[\w-]+\.[\w-]+/g, "<redacted-jwt>");
  };
  const save = (name: string, value: unknown) => {
    const path = join(output, name);
    mkdirSync(dirname(path), { recursive: true });
    const staging = join(dirname(path), `.writing-${randomUUID()}`);
    try {
      writeFileSync(staging, redact(JSON.stringify(value, null, 2)) + "\n", { flag: "wx" });
      renameSync(staging, path);
    } catch (error) {
      try { rmSync(staging, { force: true }); }
      catch (cleanupError) { throw new Error(`${error}; cleaning up staged evidence: ${cleanupError}`, { cause: error }); }
      throw error;
    }
  };
  const protect = (...values: string[]) => values.forEach(value => { if (value) secrets.add(value); });
  const report = {
    scope: scope(filter), filter,
    profiles: [...new Set(rows.filter(row => row.lane === "inbound").map(row =>
      row.inboundAPI === responsesAPI ? responsesAPI : row.inboundAPI === anthropicMessages.name ? anthropicMessages.name : openAIChat.name))],
    candidate: { revision: "unknown", checkoutStatus: "unknown" }, baseline,
    laneEvidence: {} as Record<string, unknown>, expectedRows: rows.map(row => row.id),
    rows: [] as Result[], errors: [] as string[],
  };
  const record = (row: Result) => {
    report.rows.push(row);
    console.log(`${row.outcome}: ${row.id}${row.failedStage ? ` (${row.failedStage})` : ""}`);
    save("report.json", { ...report, errors: [...report.errors, "runner did not complete"] });
  };
  try {
    signal.throwIfAborted();
    report.candidate.revision = (await command("git", ["rev-parse", "HEAD"], { cwd: repository, signal })).trim();
    signal.throwIfAborted();
    report.candidate.checkoutStatus = (await command("git", ["--no-optional-locks", "status", "--porcelain", "--untracked-files=all"], { cwd: repository, signal })).trim();
    if (inbound.length) {
      const evidence = await runInbound(inbound, gateway, tools, signal, save, record, protect, requiredResponsesTerminals);
      report.rows = evidence.rows.map(row => rowResult(row, row));
      report.laneEvidence.inbound = evidence.metadata;
      report.errors.push(...evidence.errors.map(error => `inbound ${evidence.stage}: ${error}`));
    }
    if (wireRows.length) {
      try {
        const image = values["grafana-image"] ?? (process.env.GRAFANA_VERSION && `grafana/${process.env.GRAFANA_IMAGE ?? "grafana"}:${process.env.GRAFANA_VERSION}`);
        if (!image) throw new Error("set GRAFANA_VERSION or pass --grafana-image");
        const platform = values["grafana-platform"] ?? process.env.GRAFANA_PLATFORM;
        let plugin = values["plugin-dir"] ?? process.env.AI_GATEWAY_PLUGIN_DIR;
        if (!plugin) {
          await command("env", [...(platform ? [`GRAFANA_PLATFORM=${platform}`] : []), "mise", "run", "build-ai-gateway-conformance-plugin"], { cwd: repository, signal, timeout: 600_000 });
          plugin = join(gateway, "dist");
        }
        const evidence = await runProviderWire(wireRows, {
          pluginDirectory: resolve(caller, plugin), image, platform, signal, protect,
          save: (name, value) => save(`providerwire/${name}`, value),
          record: (row, metadata) => {
            report.laneEvidence.providerwire = metadata;
            record(wireResult(row));
          },
        });
        report.rows = [...report.rows.filter(row => row.lane !== "providerwire"), ...evidence.rows.map(wireResult)];
        report.laneEvidence.providerwire = evidence.metadata;
        report.errors.push(...evidence.errors.map(error => `providerwire: ${error}`));
      } catch (error) { report.errors.push(`providerwire setup: ${error}`); }
    }
  } catch (error) {
    report.errors.push(String(error));
  } finally {
    // Reconcile before adding any diagnostics for missing rows: a display placeholder is not a result.
    report.errors.push(...checkResults(rows, report.rows));
    const seen = new Set(report.rows.map(row => row.id));
    for (const row of rows) if (!seen.has(row.id)) {
      report.rows.push(rowResult(row, {
        stage: "setup", outcome: "not-executed", invoked: false, errors: ["runner did not return a result"],
      }));
    }
    save("report.json", report);
    const heading = `# Gateway conformance: ${report.scope}${filter.lane ? ` (${filter.lane})` : ""}`;
    writeFileSync(join(output, "summary.md"), redact([
      heading, "", `${report.rows.filter(row => row.outcome === "passed").length}/${rows.length} selected rows passed.`, "",
      ...report.rows.map(row => `- ${row.outcome}: \`${row.id}\` — ${row.host}${row.failedStage ? `; ${row.failedStage}` : ""}${row.artifact ? `; [evidence](${row.artifact})` : ""}`),
      "", ...report.errors.map(error => `- Harness error: ${error}`), "",
    ].join("\n")));
    console.log(`Report: ${join(output, "report.json")}`);
  }
  return { output, passed: !signal.aborted && report.errors.length === 0 && report.rows.every(row => row.outcome === "passed") };
}

if (import.meta.main) {
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  runGatewayConformance(process.argv.slice(2), controller.signal).then(({ passed }) => {
    if (!passed) process.exitCode = 1;
  }).catch(error => { console.error(error); process.exitCode = 1; });
}
