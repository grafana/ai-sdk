import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { runProviderWire } from "./gateway.mts";
import { discoverMatrix } from "./gateway-matrix.mts";
import { command } from "./gateway-runtime.mts";
import { anthropicMessages, officialProfileRoot, openAIChat } from "./official-profile.mts";
import { inboundInventory, runInbound, type InboundRow } from "./gateway-inbound.mts";
import { checkResults, scope, selectRows, selector, type Identity, type Result, type Selection } from "./gateway-conformance-report.mts";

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

export function discoverGatewayInventory(root: string, gateway: string, deps: Record<string, string>, filter: Selection) {
  const includesLane = (lane: Identity["lane"]) =>
    (filter.lane === undefined || filter.lane === lane) && (filter.id === undefined || filter.id.startsWith(`${lane}/`));
  const wireRows = includesLane("providerwire") ? discoverMatrix(root).rows : [];
  const wireVersion = wireRows.length ? pinnedModule(root, "github.com/grafana/ai-sdk/providers/grafana") : undefined;
  const wireIdentities = wireRows.map((row): Identity => ({
    id: `providerwire/${row.id}`, lane: "providerwire", scenario: row.name,
    client: row.client, clientVersion: row.client === "go" ? `${wireVersion} (local checkout replacement)` : deps["@ai-sdk/gateway"],
    inboundAPI: "providerwire-v4", nativeBackend: backends[row.provider] ?? row.provider,
    host: "grafana-container", source: row.name.includes("/upstream/") ? "upstream" : "recorded",
  }));
  const inbound = includesLane("inbound") ? inboundInventory(officialProfileRoot(root), {
    "openai-go": pinnedModule(gateway, "github.com/openai/openai-go/v3"),
    "openai-node": deps.openai,
    "anthropic-go": pinnedModule(gateway, "github.com/anthropics/anthropic-sdk-go/v2"),
    "anthropic-node": deps["@anthropic-ai/sdk"],
  }) : [];
  return { rows: selectRows<Identity>([...wireIdentities, ...inbound], filter), wireRows, inbound };
}

async function main() {
  const { values, filter } = cli();
  const baseline = parse(readFileSync(join(root, "upstream.yaml"), "utf8"));
  const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
  const { rows, wireRows, inbound } = discoverGatewayInventory(root, gateway, deps, filter);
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
  const save = (name: string, value: unknown) => writeFileSync(join(output, name), redact(JSON.stringify(value, null, 2)) + "\n");
  const report = {
    scope: scope(filter), filter,
    profiles: [...new Set(rows.filter(row => row.lane === "inbound").map(row =>
      row.inboundAPI === anthropicMessages.name ? anthropicMessages.name : openAIChat.name))],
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
    const inboundIDs = new Set(rows.filter(row => row.lane === "inbound").map(row => row.id));
    const selectedInbound: InboundRow[] = inbound.filter(row => inboundIDs.has(row.id));
    if (selectedInbound.length) {
      const evidence = await runInbound(selectedInbound, gateway, tools, controller.signal, save, record, secret => secrets.add(secret));
      report.laneEvidence.inbound = evidence.metadata;
      report.errors.push(...evidence.errors.map(error => `inbound ${evidence.stage}: ${error}`));
    }
    const selectedWire = rows.filter(row => row.lane === "providerwire");
    if (selectedWire.length) {
      try {
        if (process.platform !== "linux") throw new Error("ProviderWire requires Linux with a local Docker daemon");
        const image = values["grafana-image"] ?? (process.env.GRAFANA_VERSION && `grafana/${process.env.GRAFANA_IMAGE ?? "grafana"}:${process.env.GRAFANA_VERSION}`);
        if (!image) throw new Error("set GRAFANA_VERSION or pass --grafana-image");
        let plugin = values["plugin-dir"] ?? process.env.AI_GATEWAY_PLUGIN_DIR;
        if (!plugin) {
          await command("mise", ["run", "build-ai-gateway-plugin"], { cwd: repository, signal: controller.signal, timeout: 600_000 });
          plugin = join(gateway, "dist");
        }
        const identities = new Map(selectedWire.map(row => [row.id, row]));
        const raw = await runProviderWire({ "plugin-dir": resolve(caller, plugin), "grafana-image": image, output: join(output, "providerwire") },
          controller.signal, scope(filter) === "filtered" ? wireRows.filter(row => identities.has(`providerwire/${row.id}`)) : undefined);
        report.laneEvidence.providerwire = raw.metadata;
        report.errors.push(...raw.errors.map(error => `providerwire: ${error}`));
        for (const row of raw.rows) {
          const id = `providerwire/${row.id}`;
          const identity = identities.get(id);
          if (!identity) { report.errors.push(`unexpected result: ${id}`); continue; }
          record({
            ...identity, selector: selector(identity), outcome: row.outcome, invoked: row.invoked,
            failedStage: row.outcome === "passed" ? null : row.stage, errors: row.errors,
            artifact: row.artifact ? `providerwire/${row.artifact}` : undefined,
          });
        }
      } catch (error) { report.errors.push(`providerwire setup: ${error}`); }
    }
  } catch (error) {
    report.errors.push(String(error));
  } finally {
    // Reconcile before adding any diagnostics for missing rows: a display placeholder is not a result.
    report.errors.push(...checkResults(rows, report.rows));
    const seen = new Set(report.rows.map(row => row.id));
    for (const row of rows) if (!seen.has(row.id)) {
      report.rows.push({ ...identityOnly(row), selector: selector(row),
        outcome: "not-executed", invoked: false, failedStage: "setup", errors: ["runner did not return a result"] });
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

function identityOnly({ id, lane, scenario, client, clientVersion, inboundAPI, nativeBackend, host, source }: Identity): Identity {
  return { id, lane, scenario, client, clientVersion, inboundAPI, nativeBackend, host, source };
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
