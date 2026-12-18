#!/usr/bin/env tsx

import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { createSourceIdNormalizer, loadConfig, type TestCase } from "./common.mts";
import { balanceReplayLanes, replayInstance, replayLaneCount } from "./gateway-lanes.mts";
import { addRowErrors, discoverMatrix, inventoryErrors, invokeClient, measurePhase, parseComparisonErrors, runMatrix, summarize, type Execution, type Row, type RowResult, type RowTimings, type Stage } from "./gateway-matrix.mts";
import { backendKey, buildModuleEvidence, command, route, routePrefix, StackError, startStack, type Route, type Stack } from "./gateway-runtime.mts";
import { replayImage, startReplayStack } from "./gateway-replay-stack.mts";
import { pluginIdentity, selectGrafanaImage, selectImage, stagePlugin } from "./gateway-image.mts";
import { loadReplayFixture, replayAdapter, replayRequestErrors, type ReplayFixture, type ReplaySession } from "./replay.mts";
import { normalizeOpenAIApprovalToolCallIds, type ScenarioResult } from "./scenario.mts";
import { bedrockReplayCredentials, redactReplaySecrets } from "./gateway-native-replay.mts";

const tools = import.meta.dirname;
const root = resolve(tools, "..");
const repository = resolve(root, "../..");
const clientTimeout = 65_000;
const maxDriverOutput = 64 * 1024;

async function main() {
  const { values } = parseArgs({ options: { "plugin-dir": { type: "string" }, "grafana-image": { type: "string" }, "grafana-platform": { type: "string" }, scenario: { type: "string" }, client: { type: "string" }, output: { type: "string" } } });
  const { scenario, client } = values;
  if (client !== undefined && client !== "go" && client !== "typescript") throw new Error("client must be go or typescript");
  if (!values["plugin-dir"] || !values["grafana-image"]) throw new Error("--plugin-dir and --grafana-image are required");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  const output = resolve(values.output ?? join(root, "gateway-results"));
  mkdirSync(output, { recursive: true });
  for (const name of readdirSync(output)) {
    if (/^(?:report\.json|summary\.md|stack-startup\.json|stack-logs\.json|row-\d+\.json)$/.test(name)) rmSync(join(output, name));
  }
  const secrets: string[] = [];
  const redact = (value: string) => redactReplaySecrets(value, secrets);
  const save = (name: string, contents: string) => {
    const staging = join(output, `.writing-${randomUUID()}`);
    try {
      writeFileSync(staging, redact(contents), { flag: "wx" });
      renameSync(staging, join(output, name));
    } catch (error) {
      rmSync(staging, { force: true });
      throw error;
    }
  };
  const saveJSON = (name: string, value: unknown) => save(name, JSON.stringify(value, null, 2) + "\n");
  const report = { scope: scenario || client ? "filtered" : "full", filter: values, metadata: {} as Record<string, unknown>, rows: [] as RowResult[], errors: [] as string[] };
  try {
    const { rows } = discoverMatrix(root, { scenario, client });
    report.rows = rows.map(row => ({ ...row, outcome: "not-executed", stage: "harness", invoked: false, errors: ["runner did not complete"] }));
    const indices = new Map(rows.map((row, index) => [row.id, index]));
    const checkpoint = (metadata: Record<string, unknown>) => {
      saveJSON("report.json", { ...report, metadata, errors: ["runner did not complete"] });
    };
    checkpoint(report.metadata);
    const run = await runProviderWire(rows, {
      pluginDirectory: resolve(values["plugin-dir"]), image: values["grafana-image"], platform: values["grafana-platform"] ?? process.env.GRAFANA_PLATFORM, signal: controller.signal,
      save: saveJSON, protect: (...values) => { secrets.push(...values); },
      record: (row, metadata) => {
        report.rows[indices.get(row.id)!] = row;
        console.log(`${row.outcome}: ${row.id} (${row.stage})`);
        checkpoint(metadata);
      },
    });
    report.rows = run.rows;
    report.metadata = run.metadata;
    report.errors.push(...run.errors);
  } catch (error) {
    report.errors.push(String(error));
  }
  try {
    save("summary.md", summarize(report.rows) + (report.errors.length ? `\n## Harness errors\n\n${report.errors.join("\n")}\n` : ""));
  } catch (error) {
    report.errors.push(`saving run summary: ${error}`);
  }
  try { saveJSON("report.json", report); }
  catch (error) {
    rmSync(join(output, "summary.md"), { force: true });
    throw error;
  }
  console.log(`Report: ${join(output, "report.json")}`);
  if (report.errors.length || report.rows.some(row => row.outcome !== "passed")) process.exitCode = 1;
}

export async function prepareWireRoutes<R extends Row, B extends { ports: Record<string, number> }>(rows: readonly R[], signal: AbortSignal, startReplay: (providers: string[]) => Promise<B>, assignments: readonly number[] = balanceReplayLanes(rows, 1)) {
  const prepared = new Map<R, { fixture: ReplayFixture; config: ReturnType<typeof loadConfig>; lane: number }>();
  const routes = new Map<R, { route: Route; fixture: ReplayFixture }>();
  const unrouted = new Map<R, string>();
  for (const [index, row] of rows.entries()) {
    signal.throwIfAborted();
    try {
      replayAdapter(row.provider);
      prepared.set(row, { fixture: loadReplayFixture(row), config: loadConfig(row.dir), lane: assignments[index] });
    } catch (error) { unrouted.set(row, String(error)); }
  }
  const providers = [...new Set([...prepared.keys()].map(row => row.provider))];
  const replay = providers.length ? await startReplay(providers) : undefined;
  if (replay) {
    for (const [row, { fixture, config, lane }] of prepared) {
      try {
        const instance = replayInstance(row.provider, lane);
        const port = replay.ports[instance];
        if (!port) throw new Error(`missing ${instance} replay listener`);
        routes.set(row, { fixture, route: route(row.id, row.provider, config, port, lane) });
      } catch (error) { unrouted.set(row, String(error)); }
    }
  }
  return { routes, unrouted, replay };
}

export async function runProviderWire<R extends Row>(rows: readonly R[], { pluginDirectory, image, platform, signal, save, protect, record }: {
  pluginDirectory: string;
  image: string;
  platform?: string;
  signal: AbortSignal;
  save: (artifact: string, value: unknown) => void | Promise<void>;
  protect: (...values: string[]) => void;
  record?: (result: R & Execution<Stage>, metadata: Record<string, unknown>) => void | Promise<void>;
}) {
  const errors = inventoryErrors(rows);
  const metadata: Record<string, unknown> = {};
  if (errors.length) return { rows: [], errors, metadata };
  const lanes = Math.min(rows.length, replayLaneCount());
  const assignments = balanceReplayLanes(rows, lanes);
  const timings = { setupMs: 0, rowsMs: 0, cleanupMs: 0 };
  Object.assign(metadata, { lanes, timings });
  let phaseStarted = performance.now();
  const bedrockCredentials = bedrockReplayCredentials();
  const { AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN } = bedrockCredentials;
  const protectedValues: string[] = [];
  const trackSecrets = (...values: string[]) => {
    protectedValues.push(...values);
    protect(...values);
  };
  type Replay = Awaited<ReturnType<typeof startReplayStack>>;
  let targets: Awaited<ReturnType<typeof prepareWireRoutes<R, Replay>>> | undefined;
  let stack: Stack | undefined;
  let replay: Replay | undefined;
  let buildDirectory: string | undefined;
  let binary = "";
  let unavailable: string | undefined;
  let run: Awaited<ReturnType<typeof runMatrix<R, Stage>>>;
  try {
    try {
      signal.throwIfAborted();
      if (process.platform !== "linux" && process.platform !== "darwin") throw new Error("gateway conformance requires native Linux Docker or macOS Docker Desktop");
      trackSecrets(backendKey, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN);
      buildDirectory = realpathSync(mkdtempSync(join(tmpdir(), "gateway-conformance-build-")));
      trackSecrets(buildDirectory);
      const host = await runMetadata(signal);
      Object.assign(metadata, host);
      const grafana = await selectGrafanaImage(image, platform, host.dockerServer, signal);
      metadata.grafanaImage = grafana;
      const stagedPlugin = join(buildDirectory, "plugin");
      stagePlugin(pluginDirectory, stagedPlugin);
      const plugin = await pluginIdentity(stagedPlugin, grafana, host.sourceRevision, signal);
      metadata.plugin = { ...plugin, directory: pluginDirectory, backendModules: buildModuleEvidence(plugin.backendModules) };
      const sidecar = await selectImage(replayImage, undefined, signal);
      metadata.replayImage = sidecar;
      binary = join(buildDirectory, "gateway-client");
      await command("go", ["build", "-mod=readonly", "-tags", "conformance", "-o", binary, "./cmd/gateway-client"], { cwd: root, timeout: 180_000, signal });
      targets = await prepareWireRoutes(rows, signal, providers => startReplayStack({ image: sidecar, providers, credentials: bedrockCredentials, signal, lanes, protect: trackSecrets }), assignments);
      replay = targets.replay;
      if (replay && targets.routes.size) {
        const boots: Stack["boots"] = [];
        metadata.boots = boots;
        stack = await startStack({
          boots, image: grafana, pluginDirectory: stagedPlugin, network: replay.network, url: replay.url,
          routes: [...targets.routes.values()].map(target => target.route), native: replay.native, signal, trackSecrets,
          settingsSource: readFileSync(join(repository, "ai-gateway/provisioning/grafana.ini"), "utf8"),
          provisioningSource: readFileSync(join(repository, "ai-gateway/provisioning/plugins/apps.yaml"), "utf8"),
        });
        metadata.rejectedProviders = Object.fromEntries(stack.rejected);
      }
    } catch (error) {
      errors.push(String(error));
      unavailable = "infrastructure setup did not finish";
      if (error instanceof StackError) {
        try { await save("stack-startup.json", { error: error.message, ...error.evidence }); }
        catch (saveError) { errors.push(`saving stack startup evidence: ${saveError}`); }
      }
    }
    timings.setupMs = performance.now() - phaseStarted;
    phaseStarted = performance.now();
    const running = stack;
    const backend = replay;
    const admitted = new Set(running?.admitted.map(r => r.rowID));
    run = await runMatrix<R, Stage>(rows, {
      signal, stage: "harness", lanes, assignments, unavailable: () => unavailable, record: record && (row => record(row, metadata)),
      attempt: async (row, execution, index) => {
        const target = targets?.routes.get(row);
        const rejection = running?.rejected.get(row.provider);
        const started = new Date();
        const evidence = await executeWireRow(row, execution, binary, signal, () => {
          if (!target || !running || !backend) throw new Error(targets?.unrouted.get(row) ?? "row has no replay route");
          if (rejection) {
            execution.outcome = "failed";
            execution.stage = "provider-setup";
            throw new Error(`gateway rejected the ${row.provider} provider configuration at startup; client not invoked`);
          }
          if (!admitted.has(row.id)) throw new Error("row is missing from the admitted gateway catalog");
          return {
            baseURL: `${running.url}${routePrefix}`, token: running.token, modelID: target.route.modelID,
            activate: async () => {
              try { await backend.activate(target.route.instance, row.id, target.fixture); }
              catch (error) { unavailable = `replay activation did not complete for ${row.id}`; throw error; }
            },
            deactivate: async () => {
              try { return await backend.deactivate(target.route.instance); }
              catch (error) { unavailable = `replay deactivation did not complete for ${row.id}`; throw error; }
            },
          };
        }, protectedValues);
        const artifact = execution.artifact = `row-${index}.json`;
        const details: Record<string, unknown> = { route: target?.route, ...evidence, startupLogs: rejection?.evidence };
        if (!signal.aborted && execution.invoked && running && execution.errors.length) {
          try { details.gatewayLogs = await measurePhase(evidence.timings, "dockerLogsMs", () => running.logs(started, new Date())); }
          catch (error) { addRowErrors(execution, "harness", [`collecting gateway logs: ${error}`]); }
          if (execution.errors.length && !unavailable) {
            try {
              if (!(await running.alive())) unavailable = `gateway stack stopped while running ${row.id}`;
            } catch (error) {
              addRowErrors(execution, "harness", [`checking gateway stack: ${error}`]);
            }
          }
        }
        return result => save(artifact, { result, ...details });
      },
    });
    timings.rowsMs = performance.now() - phaseStarted;
  } finally {
    phaseStarted = performance.now();
    if (stack) {
      if (!signal.aborted) {
        try { await save("stack-logs.json", { gatewayLogs: await stack.logs() }); }
        catch (error) { errors.push(`collecting run logs: ${error}`); }
      }
      try { await stack.close(); }
      catch (error) { errors.push(`gateway stack cleanup: ${error}`); }
    }
    if (replay) {
      try {
        const finish = await replay.close();
        errors.push(...finish.stray, ...finish.errors);
      } catch (error) { errors.push(`replay stack cleanup: ${error}`); }
    }
    if (buildDirectory) {
      try { rmSync(buildDirectory, { recursive: true, force: true }); }
      catch (error) { errors.push(`build directory cleanup: ${error}`); }
    }
    timings.cleanupMs = performance.now() - phaseStarted;
    if (signal.aborted) errors.push("gateway run canceled");
  }
  return { rows: run.rows, errors: [...run.errors, ...errors], metadata };
}

type WireTarget = {
  baseURL: string; token: string; modelID: string;
  activate: () => Promise<void>;
  deactivate: () => Promise<ReplaySession>;
};

export async function executeWireRow(row: Row, execution: Execution<Stage>, binary: string, signal: AbortSignal, connect: () => WireTarget, protectedValues: string[] = []) {
  const { name, dir, provider } = row;
  const testCase = { name, dir, provider };
  let finish: WireTarget["deactivate"] | undefined;
  let session: ReplaySession | undefined;
  let capture: ScenarioResult | undefined;
  let driverOutput: string | undefined;
  const timings: RowTimings = {};
  try {
    signal.throwIfAborted();
    const target = connect();
    await measurePhase(timings, "replayActivateMs", () => target.activate());
    finish = target.deactivate;
    execution.stage = "execution";
    const input = { operation: "execute", directory: dir, testCase, baseURL: target.baseURL, token: target.token, modelID: target.modelID };
    const options = { input, timeout: clientTimeout, signal, timings };
    const captured = row.client === "go"
      ? await invokeClient(execution, binary, [], options)
      : await invokeClient(execution, process.execPath, ["--import", "tsx", join(tools, "gateway-typescript.mts")], { ...options, cwd: tools });
    execution.stage = "harness";
    try {
      const parsed = JSON.parse(captured) as ScenarioResult;
      if (!Array.isArray(parsed?.chunks) || !Array.isArray(parsed?.usage)) throw new Error("invalid client capture shape");
      capture = parsed;
    } catch {
      const secrets = [...new Set([target.token, ...protectedValues])].sort((a, b) => b.length - a.length);
      driverOutput = redactReplaySecrets(captured, secrets).slice(0, maxDriverOutput);
      throw new Error("invalid client capture");
    }
    if (row.client === "go" && row.provider === "openai") {
      capture.chunks = normalizeOpenAIApprovalToolCallIds(row.provider, capture.chunks.map(createSourceIdNormalizer()));
    }
    execution.stage = "comparison";
  } catch (error) {
    addRowErrors(execution, execution.stage, [String(error)]);
  }
  try { if (finish) session = await measurePhase(timings, "replayDeactivateMs", finish); }
  catch (error) { addRowErrors(execution, "harness", [`deactivating replay: ${error}`]); }
  if (session) addRowErrors(execution, "harness", replayRequestErrors(session));
  const requests = session?.requests ?? (finish ? undefined : []);
  if (requests && (execution.invoked || execution.stage === "provider-setup")) {
    if (!signal.aborted) {
      try {
        const differences = await measurePhase(timings, "comparisonMs", () => compareWireCapture(binary, testCase, capture, requests, signal));
        addRowErrors(execution, "comparison", differences);
      }
      catch (error) { addRowErrors(execution, "harness", [`comparison failed: ${error}`]); }
    } else {
      addRowErrors(execution, execution.stage, ["run canceled before comparison"]);
    }
  }
  return {
    timings, ...(capture && { capture }), ...(driverOutput !== undefined && { driverOutput }),
    ...(requests ? { requestCount: session?.requestCount ?? 0, requests } : { nativeEvidence: "unavailable", comparisonSkipped: "native evidence unavailable" }),
  };
}

export async function compareWireCapture(binary: string, { name, dir, provider }: TestCase, capture: ScenarioResult | undefined, requests: ReplaySession["requests"], signal: AbortSignal) {
  const result = capture ?? { chunks: [], usage: [], object: null };
  const input = { operation: "compare", testCase: { name, dir, provider }, result, requests, gateway: true };
  return parseComparisonErrors(await command(binary, [], { input, signal }));
}

async function runMetadata(signal: AbortSignal) {
  return {
    baseline: parse(readFileSync(join(root, "upstream.yaml"), "utf8")),
    clientPackages: JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies,
    sourceRevision: (await command("git", ["rev-parse", "HEAD"], { cwd: repository, signal })).trim(),
    checkoutStatus: await command("git", ["status", "--short"], { cwd: repository, signal }),
    goVersion: (await command("go", ["version"], { signal })).trim(),
    runnerHost: { os: process.platform, arch: process.arch },
    dockerServer: JSON.parse(await command("docker", ["version", "--format", "{{json .Server}}"], { signal })),
  };
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
