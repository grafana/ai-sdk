import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { runProviderWire } from "./gateway.mts";
import { discoverMatrix, type Row } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";
import { officialProfileRoot } from "./official-profile.mts";
import { inboundInventory, runInbound } from "./gateway-inbound.mts";
import { checkResults, identityOnly, matchingRows, rowResult, scope, type Identity, type Result, type Selection } from "./gateway-conformance-report.mts";

const tools = import.meta.dirname;
const root = dirname(tools);
const repository = resolve(root, "../..");
const gateway = join(repository, "ai-gateway");
const backends: Record<string, string> = {
  openai: "openai-responses", "openai-compatible": "openai-chat-completions", anthropic: "anthropic-messages", bedrock: "bedrock-converse",
};

function pinnedModule(directory: string, module: string) {
  const line = readFileSync(join(directory, "go.mod"), "utf8").split("\n").find(line => line.trim().startsWith(module + " v"));
  if (!line) throw new Error(`missing Go version for ${module}`);
  return line.trim().split(/\s+/)[1];
}

function cli() {
  const { values } = parseArgs({ options: {
    lane: { type: "string" }, scenario: { type: "string" }, client: { type: "string" },
    backend: { type: "string" }, row: { type: "string" }, output: { type: "string" },
    "plugin-dir": { type: "string" }, "grafana-image": { type: "string" },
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

type RunContext = {
  signal: AbortSignal;
  plugin?: string;
  image?: string;
  caller: string;
  save: (artifact: string, value: unknown) => void;
  protect: (...values: string[]) => void;
  record: (row: Result) => void;
};

type LaneEvidence = { metadata: Record<string, unknown>; errors: string[] };
interface LanePlan {
  lane: Identity["lane"];
  rows: Identity[];
  profiles: string[];
  run: (context: RunContext) => Promise<LaneEvidence>;
}

export function discoverGatewayInventory(root: string, gateway: string, deps: Record<string, string>, filter: Selection) {
  const lanes: LanePlan[] = [];
  function plan<R extends Identity & { profile?: string }>(lane: Identity["lane"], discover: () => R[], run: (rows: R[], context: RunContext) => Promise<LaneEvidence>) {
    if ((filter.lane !== undefined && filter.lane !== lane) || (filter.id !== undefined && !filter.id.startsWith(`${lane}/`))) return;
    const selected = matchingRows(discover(), filter);
    if (selected.length) lanes.push({ lane, rows: selected.map(identityOnly), profiles: selected.flatMap(row => row.profile ? [row.profile] : []), run: ctx => run(selected, ctx) });
  }
  plan("providerwire", () => {
    const { rows } = discoverMatrix(root);
    const wireVersion = pinnedModule(root, "github.com/grafana/ai-sdk/providers/grafana");
    return rows.map((row): Identity & { wire: Row } => ({
      id: `providerwire/${row.id}`, lane: "providerwire", scenario: row.name, wire: row,
      client: row.client, clientVersion: row.client === "go" ? `${wireVersion} (local checkout replacement)` : deps["@ai-sdk/gateway"],
      inboundAPI: "providerwire-v4", nativeBackend: backends[row.provider] ?? row.provider,
      host: "grafana-container", source: row.name.includes("/upstream/") ? "upstream" : "recorded",
    }));
  }, async (rows, { plugin, image, caller, signal, save, record, protect }) => {
    if (process.platform !== "linux") throw new Error("ProviderWire requires Linux with a local Docker daemon");
    image ??= process.env.GRAFANA_VERSION && `grafana/${process.env.GRAFANA_IMAGE ?? "grafana"}:${process.env.GRAFANA_VERSION}`;
    if (!image) throw new Error("set GRAFANA_VERSION or pass --grafana-image");
    plugin ??= process.env.AI_GATEWAY_PLUGIN_DIR;
    if (!plugin) {
      await command("mise", ["run", "build-ai-gateway-plugin"], { cwd: repository, signal, timeout: 600_000 });
      plugin = join(gateway, "dist");
    }
    return runProviderWire(rows.map(item => ({ ...item.wire, identity: identityOnly(item) })), {
      signal, pluginDirectory: resolve(caller, plugin), image, protect,
      save: (artifact, value) => save(`providerwire/${artifact}`, value),
      record: ({ identity }, execution) => record(rowResult(identity, {
        ...execution, artifact: execution.artifact ? `providerwire/${execution.artifact}` : undefined,
      })),
    });
  });
  plan("inbound", () => inboundInventory(officialProfileRoot(root), {
    "openai-go": pinnedModule(gateway, "github.com/openai/openai-go/v3"),
    "openai-node": deps.openai,
    "anthropic-go": pinnedModule(gateway, "github.com/anthropics/anthropic-sdk-go/v2"),
    "anthropic-node": deps["@anthropic-ai/sdk"],
  }), (rows, ctx) => runInbound(rows, { ...ctx, gateway, tools }));
  if (!lanes.length) throw new Error("no rows matched the Gateway inventory");
  return { rows: lanes.flatMap(lane => lane.rows), lanes };
}

async function main() {
  const { values, filter } = cli();
  const baseline = parse(readFileSync(join(root, "upstream.yaml"), "utf8"));
  const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
  const { rows, lanes } = discoverGatewayInventory(root, gateway, deps, filter);
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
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
    writeFileSync(path, redact(JSON.stringify(value, null, 2)) + "\n");
  };
  const report = {
    scope: scope(filter), filter,
    profiles: [...new Set(lanes.flatMap(lane => lane.profiles))],
    candidate: { revision: "unknown", checkoutStatus: "unknown" }, baseline,
    laneEvidence: {} as Record<string, unknown>, expectedRows: rows.map(row => row.id),
    rows: [] as Result[], errors: [] as string[],
  };
  const record = (row: Result) => {
    report.rows.push(row);
    console.log(`${row.outcome}: ${row.id}${row.failedStage ? ` (${row.failedStage})` : ""}`);
    save("report.json", report);
  };
  try {
    report.candidate.revision = (await command("git", ["rev-parse", "HEAD"], { cwd: repository })).trim();
    report.candidate.checkoutStatus = (await command("git", ["status", "--short"], { cwd: repository })).trim();
    const context: RunContext = {
      signal: controller.signal, plugin: values["plugin-dir"], image: values["grafana-image"], caller, save, record,
      protect: (...values) => values.forEach(value => { if (value) secrets.add(value); }),
    };
    for (const { lane, run } of lanes.toReversed()) {
      try {
        const evidence = await run(context);
        report.laneEvidence[lane] = evidence.metadata;
        report.errors.push(...evidence.errors.map(error => `${lane}: ${error}`));
      } catch (error) { report.errors.push(`${lane} setup: ${error}`); }
    }
  } catch (error) {
    report.errors.push(String(error));
  } finally {
    // Reconcile before adding any diagnostics for missing rows: a display placeholder is not a result.
    report.errors.push(...checkResults(rows, report.rows));
    const seen = new Set(report.rows.map(row => row.id));
    for (const row of rows) if (!seen.has(row.id)) {
      report.rows.push(rowResult(row, { stage: "setup", outcome: "not-executed", invoked: false, errors: ["runner did not return a result"] }));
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
  if (report.errors.length || report.rows.some(row => row.outcome !== "passed")) process.exitCode = 1;
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
