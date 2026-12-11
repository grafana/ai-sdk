#!/usr/bin/env tsx

import { randomUUID } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { createSourceIdNormalizer, loadConfig, type TestCase } from "./common.mts";
import { addRowErrors, discoverMatrix, inventoryErrors, invokeClient, parseComparisonErrors, runMatrix, summarize, type Execution, type Row, type RowResult, type Stage } from "./gateway-matrix.mts";
import { backendKey, buildModuleEvidence, command, route, routePrefix, StackError, startStack, type Route, type Stack } from "./gateway-runtime.mts";
import { loadReplayFixture, replayRequestErrors, startReplayServer, type ReplayFixture, type ReplayServer, type ReplaySession } from "./replay.mts";
import { normalizeOpenAIApprovalToolCallIds, type ScenarioResult } from "./scenario.mts";
import { bedrockReplayCredentials, checkBedrockRequest, redactReplaySecrets, startNativeReplayProxy } from "./gateway-native-replay.mts";

const tools = import.meta.dirname;
const root = resolve(tools, "..");
const repository = resolve(root, "../..");
const clientTimeout = 65_000;
const maxDriverOutput = 64 * 1024;
const pluginArchitectures: Partial<Record<NodeJS.Architecture, string>> = { x64: "amd64", arm64: "arm64" };

async function main() {
  const { values } = parseArgs({ options: { "plugin-dir": { type: "string" }, "grafana-image": { type: "string" }, scenario: { type: "string" }, client: { type: "string" }, output: { type: "string" } } });
  const { scenario, client } = values;
  if (client !== undefined && client !== "go" && client !== "typescript") throw new Error("client must be go or typescript");
  if (!values["plugin-dir"] || !values["grafana-image"]) throw new Error("--plugin-dir and --grafana-image are required");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  const output = resolve(values.output ?? join(root, "gateway-results"));
  mkdirSync(output, { recursive: true });
  for (const name of readdirSync(output)) {
    if (/^(?:report\.json|summary\.md|stack-startup\.json|row-\d+\.json)$/.test(name)) rmSync(join(output, name));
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
    let completed = 0;
    const checkpoint = (metadata: Record<string, unknown>) => {
      saveJSON("report.json", { ...report, metadata, errors: ["runner did not complete"] });
    };
    checkpoint(report.metadata);
    const run = await runProviderWire(rows, {
      pluginDirectory: resolve(values["plugin-dir"]), image: values["grafana-image"], signal: controller.signal,
      save: saveJSON, protect: (...values) => { secrets.push(...values); },
      record: (row, metadata) => {
        report.rows[completed++] = row;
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

export async function runProviderWire<R extends Row>(rows: readonly R[], { pluginDirectory, image, signal, save, protect, record }: {
  pluginDirectory: string;
  image: string;
  signal: AbortSignal;
  save: (artifact: string, value: unknown) => void | Promise<void>;
  protect: (...values: string[]) => void;
  record?: (result: R & Execution<Stage>, metadata: Record<string, unknown>) => void | Promise<void>;
}) {
  const errors = inventoryErrors(rows);
  const metadata: Record<string, unknown> = {};
  if (errors.length) return { rows: [], errors, metadata };
  const bedrockCredentials = bedrockReplayCredentials();
  const { AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN } = bedrockCredentials;
  const protectedValues: string[] = [];
  const trackSecrets = (...values: string[]) => {
    protectedValues.push(...values);
    protect(...values);
  };
  const replays = new Map<string, ReplayServer>();
  const routes = new Map<string, { route: Route; replay: ReplayServer; fixture: ReplayFixture }>();
  const unrouted = new Map<string, string>();
  let stack: Stack | undefined;
  let native: Awaited<ReturnType<typeof startNativeReplayProxy>> | undefined;
  let buildDirectory: string | undefined;
  let binary = "";
  let unavailable: string | undefined;
  let run: Awaited<ReturnType<typeof runMatrix<R, Stage>>>;
  try {
    try {
      signal.throwIfAborted();
      if (process.platform !== "linux") throw new Error("gateway conformance requires Linux with a local Docker daemon");
      trackSecrets(backendKey, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN);
      buildDirectory = mkdtempSync(join(tmpdir(), "gateway-conformance-build-"));
      trackSecrets(buildDirectory);
      Object.assign(metadata, await runMetadata(pluginDirectory, image, signal));
      const bridge = (await command("docker", ["network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}"], { signal })).trim();
      binary = join(buildDirectory, "gateway-client");
      await command("go", ["build", "-mod=readonly", "-tags", "conformance", "-o", binary, "./cmd/gateway-client"], { cwd: root, timeout: 180_000, signal });
      for (const row of rows) {
        signal.throwIfAborted();
        try {
          const fixture = loadReplayFixture(row);
          let replay = replays.get(row.provider);
          if (!replay) {
            replay = await startReplayServer(row.provider, bridge, row.provider === "bedrock" ? (req, body) => checkBedrockRequest(req, body, bedrockCredentials) : undefined);
            replays.set(row.provider, replay);
          }
          routes.set(row.id, { fixture, replay, route: route(row.id, row.provider, loadConfig(row.dir), Number(new URL(replay.url).port)) });
        } catch (error) {
          unrouted.set(row.id, String(error));
        }
      }
      const openai = replays.get("openai");
      const bedrock = replays.get("bedrock");
      if (openai || bedrock) native = await startNativeReplayProxy(bridge, { openai: openai?.url, bedrock: bedrock?.url }, bedrockCredentials);
      stack = await startStack({
        image, pluginDirectory, routes: [...routes.values()].map(target => target.route), native, signal, trackSecrets,
        settingsSource: readFileSync(join(repository, "ai-gateway/provisioning/grafana.ini"), "utf8"),
        provisioningSource: readFileSync(join(repository, "ai-gateway/provisioning/plugins/apps.yaml"), "utf8"),
      });
      metadata.boots = stack.boots;
      metadata.rejectedProviders = Object.fromEntries(stack.rejected);
    } catch (error) {
      errors.push(String(error));
      unavailable = "infrastructure setup did not finish";
      if (error instanceof StackError) {
        try { await save("stack-startup.json", { error: error.message, ...error.evidence }); }
        catch (saveError) { errors.push(`saving stack startup evidence: ${saveError}`); }
      }
    }
    const running = stack;
    const admitted = new Set(running?.admitted.map(r => r.rowID));
    run = await runMatrix<R, Stage>(rows, {
      signal, stage: "harness", unavailable: () => unavailable, record: record && (row => record(row, metadata)),
      attempt: async (row, execution, index) => {
        const target = routes.get(row.id);
        const rejection = running?.rejected.get(row.provider);
        const started = new Date();
        const evidence = await executeWireRow(row, execution, binary, signal, () => {
          if (!target || !running) throw new Error(unrouted.get(row.id) ?? "row has no replay route");
          if (rejection) {
            execution.outcome = "failed";
            execution.stage = "provider-setup";
            throw new Error(`gateway rejected the ${row.provider} provider configuration at startup; client not invoked`);
          }
          if (!admitted.has(row.id)) throw new Error("row is missing from the admitted gateway catalog");
          return { ...target, baseURL: `${running.url}${routePrefix}`, token: running.token, modelID: target.route.modelID };
        }, protectedValues);
        const artifact = execution.artifact = `row-${index}.json`;
        const details: Record<string, unknown> = { route: target?.route, ...evidence, startupLogs: rejection?.evidence };
        if (execution.invoked && running) {
          try { details.gatewayLogs = await running.logs(started, new Date()); }
          catch (error) { addRowErrors(execution, "harness", [`collecting gateway logs: ${error}`]); }
          if (execution.errors.length) {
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
  } finally {
    if (stack) {
      try { await stack.close(); }
      catch (error) { errors.push(`gateway stack cleanup: ${error}`); }
    }
    if (native) {
      try { await native.close(); }
      catch (error) { errors.push(`native proxy cleanup: ${error}`); }
    }
    for (const replay of replays.values()) {
      try { await replay.close(); }
      catch (error) { errors.push(`replay cleanup: ${error}`); }
      errors.push(...replay.stray);
    }
    if (buildDirectory) {
      try { rmSync(buildDirectory, { recursive: true, force: true }); }
      catch (error) { errors.push(`build directory cleanup: ${error}`); }
    }
    if (signal.aborted) errors.push("gateway run canceled");
  }
  return { rows: run.rows, errors: [...run.errors, ...errors], metadata };
}

type WireTarget = { replay: ReplayServer; fixture: ReplayFixture; baseURL: string; token: string; modelID: string };

export async function executeWireRow(row: Row, execution: Execution<Stage>, binary: string, signal: AbortSignal, connect: () => WireTarget, protectedValues: string[] = []) {
  const { name, dir, provider } = row;
  const testCase = { name, dir, provider };
  let replay: ReplayServer | undefined;
  let session: ReplaySession | undefined;
  let capture: ScenarioResult | undefined;
  let driverOutput: string | undefined;
  try {
    signal.throwIfAborted();
    const target = connect();
    replay = target.replay;
    session = replay.activate(row.id, target.fixture);
    execution.stage = "execution";
    const input = { operation: "execute", directory: dir, testCase, baseURL: target.baseURL, token: target.token, modelID: target.modelID };
    const options = { input, timeout: clientTimeout, signal };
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
  try { if (session) replay?.deactivate(); }
  catch (error) { addRowErrors(execution, "harness", [`deactivating replay: ${error}`]); }
  const requests = session?.requests ?? [];
  const replayErrors = session ? replayRequestErrors(session) : [];
  addRowErrors(execution, "harness", replayErrors);
  if (execution.invoked || execution.stage === "provider-setup") {
    if (!signal.aborted) {
      try { addRowErrors(execution, "comparison", await compareWireCapture(binary, testCase, capture, requests, signal)); }
      catch (error) { addRowErrors(execution, "harness", [`comparison failed: ${error}`]); }
    } else {
      addRowErrors(execution, execution.stage, ["run canceled before comparison"]);
    }
  }
  if (session) addRowErrors(execution, "harness", replayRequestErrors(session).slice(replayErrors.length));
  return { ...(capture && { capture }), ...(driverOutput !== undefined && { driverOutput }), requestCount: session?.requestCount ?? 0, requests };
}

export async function compareWireCapture(binary: string, { name, dir, provider }: TestCase, capture: ScenarioResult | undefined, requests: ReplaySession["requests"], signal: AbortSignal) {
  const result = capture ?? { chunks: [], usage: [], object: null };
  const input = { operation: "compare", testCase: { name, dir, provider }, result, requests, gateway: true };
  return parseComparisonErrors(await command(binary, [], { input, signal }));
}

async function runMetadata(pluginDirectory: string, image: string, signal: AbortSignal): Promise<Record<string, unknown>> {
  const architecture = pluginArchitectures[process.arch];
  if (!architecture) throw new Error(`unsupported host architecture: ${process.arch}`);
  const backend = join(pluginDirectory, `gpx_aigateway_linux_${architecture}`);
  const revision = join(pluginDirectory, "SOURCE_REVISION");
  const imageInfo = JSON.parse(await command("docker", ["image", "inspect", image], { signal }).catch(async () => {
    signal.throwIfAborted();
    await command("docker", ["pull", image], { timeout: 600_000, signal });
    return command("docker", ["image", "inspect", image], { signal });
  }))[0];
  return {
    baseline: parse(readFileSync(join(root, "upstream.yaml"), "utf8")),
    clientPackages: JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies,
    sourceRevision: (await command("git", ["rev-parse", "HEAD"], { cwd: repository, signal })).trim(),
    checkoutStatus: await command("git", ["status", "--short"], { cwd: repository, signal }),
    goVersion: (await command("go", ["version"], { signal })).trim(),
    grafanaImage: { requested: image, id: imageInfo.Id, digests: imageInfo.RepoDigests },
    plugin: {
      directory: pluginDirectory,
      sourceRevision: existsSync(revision) ? readFileSync(revision, "utf8").trim() : undefined,
      backendModules: buildModuleEvidence(await command("go", ["version", "-m", backend], { signal })),
    },
  };
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
