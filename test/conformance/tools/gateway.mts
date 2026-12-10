#!/usr/bin/env tsx

import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { parse } from "yaml";
import { createSourceIdNormalizer, loadConfig } from "./common.mts";
import { discoverMatrix, parseComparisonErrors, reconcile, summarize, type Row, type RowResult, type Stage } from "./gateway-matrix.mts";
import { addRowErrors, invokeClient, runRows, type Execution } from "./gateway-row.mts";
import { backendKey, buildModuleEvidence, command, fileSHA256, route, routePrefix, StackError, startStack, type Route, type Stack } from "./gateway-runtime.mts";
import { loadReplayFixture, replayRequestErrors, startReplayServer, type ReplayFixture, type ReplayServer, type ReplaySession } from "./replay.mts";
import { normalizeOpenAIApprovalToolCallIds, type ScenarioResult } from "./scenario.mts";
import { bedrockReplayCredentials, checkBedrockRequest, redactReplaySecrets, startBedrockProxy } from "./gateway-native-replay.mts";

const tools = dirname(fileURLToPath(import.meta.url));
const root = resolve(tools, "..");
const repository = resolve(root, "../..");
const clientTimeout = 65_000;
const pluginArchitectures: Partial<Record<NodeJS.Architecture, string>> = { x64: "amd64", arm64: "arm64" };

async function main() {
  const { values } = parseArgs({ options: { "plugin-dir": { type: "string" }, "grafana-image": { type: "string" }, scenario: { type: "string" }, client: { type: "string" }, output: { type: "string" } } });
  const { client, scenario } = values;
  if (client !== undefined && client !== "go" && client !== "typescript") throw new Error("client must be go or typescript");
  if (!values["plugin-dir"] || !values["grafana-image"]) throw new Error("--plugin-dir and --grafana-image are required");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  const { signal } = controller;
  const output = resolve(values.output ?? join(root, "gateway-results"));
  mkdirSync(output, { recursive: true });
  const secrets: string[] = [];
  const redact = (value: string) => redactReplaySecrets(value, secrets);
  const save = (path: string, value: unknown) => writeFileSync(join(output, path), redact(JSON.stringify(value, null, 2)) + "\n");
  const report = { scope: scenario || client ? "filtered" : "full", filter: values, metadata: {} as Record<string, unknown>, rows: [] as RowResult[], errors: [] as string[] };
  const { rows: results, errors } = report;
  let rows: Row[] = [];
  try {
    rows = discoverMatrix(root, { scenario, client }).rows;
    const evidence = await runProviderWire(rows, {
      pluginDirectory: resolve(values["plugin-dir"]), image: values["grafana-image"], signal, save,
      protect: (...values) => { secrets.push(...values); },
      record: (row, execution) => {
        results.push({ ...row, ...execution });
        console.log(`${execution.outcome}: ${row.id} (${execution.stage})`);
        save("report.json", report);
      },
    });
    report.metadata = evidence.metadata;
    errors.push(...evidence.errors);
  } catch (error) {
    errors.push(String(error));
  } finally {
    if (rows.length) errors.push(...reconcile(rows, results));
    const present = new Set(results.map(row => row.id));
    for (const row of rows) if (!present.has(row.id)) {
      results.push({ ...row, stage: "harness", invoked: false, outcome: "not-executed", errors: ["runner did not complete"] });
    }
    save("report.json", report);
    writeFileSync(join(output, "summary.md"), redact(summarize(results) + (errors.length ? `\n## Harness errors\n\n${errors.join("\n")}\n` : "")));
    console.log(`Report: ${join(output, "report.json")}`);
  }
  if (errors.length || results.some(row => row.outcome !== "passed")) process.exitCode = 1;
}

export async function runProviderWire<R extends Row>(rows: R[], { pluginDirectory, image, signal, save, protect, record }: {
  pluginDirectory: string; image: string; signal: AbortSignal;
  save: (artifact: string, value: unknown) => void;
  protect: (...values: string[]) => void;
  record: (row: R, execution: Execution<Stage>) => void;
}) {
  if (process.platform !== "linux") throw new Error("ProviderWire requires Linux with a local Docker daemon");
  const bedrockCredentials = bedrockReplayCredentials();
  const { AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN } = bedrockCredentials;
  protect(backendKey, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN);
  let metadata: Record<string, unknown> = {};
  const errors: string[] = [];
  const replays = new Map<string, ReplayServer>();
  const fixtures = new Map<string, ReplayFixture>();
  let stack: Stack | undefined;
  let native: Awaited<ReturnType<typeof startBedrockProxy>> | undefined;
  const buildDirectory = mkdtempSync(join(tmpdir(), "gateway-conformance-build-"));
  protect(buildDirectory);
  try {
    metadata = await runMetadata(pluginDirectory, image, signal);
    const bridge = (await command("docker", ["network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}"], { signal })).trim();
    const binary = join(buildDirectory, "gateway-client");
    await command("go", ["build", "-mod=readonly", "-tags", "conformance", "-o", binary, "./cmd/gateway-client"], { cwd: root, timeout: 180_000, signal });
    metadata.goDriver = { sha256: await fileSHA256(binary), modules: buildModuleEvidence(await command("go", ["version", "-m", binary], { signal })) };
    const routes = new Map<string, Route>();
    const unrouted = new Map<string, string>();
    for (const row of rows) {
      try {
        fixtures.set(row.id, loadReplayFixture(row));
        let replay = replays.get(row.provider);
        if (!replay) {
          replay = await startReplayServer(row.provider, bridge, row.provider === "bedrock" ? (req, body) => checkBedrockRequest(req, body, bedrockCredentials) : undefined);
          replays.set(row.provider, replay);
        }
        routes.set(row.id, route(row.id, row.provider, loadConfig(row.dir), Number(new URL(replay.url).port)));
      } catch (error) {
        unrouted.set(row.id, String(error));
      }
    }
    const bedrock = replays.get("bedrock");
    if (bedrock) native = await startBedrockProxy(bridge, bedrock.url, bedrockCredentials);
    stack = await startStack({
      image, pluginDirectory, routes: [...routes.values()], native, signal,
      trackSecrets: protect,
      settingsSource: readFileSync(join(repository, "ai-gateway/provisioning/grafana.ini"), "utf8"),
      provisioningSource: readFileSync(join(repository, "ai-gateway/provisioning/plugins/apps.yaml"), "utf8"),
    });
    metadata.boots = stack.boots;
    metadata.rejectedProviders = Object.fromEntries(stack.rejected);
    const admitted = new Set(stack.admitted.map(r => r.rowID));
    let stopped: string | undefined;
    async function attempt(row: R, result: Execution<Stage>, index: number) {
      if (stopped) throw new Error(stopped);
      result.outcome = "failed";
      const artifact = result.artifact = `row-${index}.json`;
      const replay = replays.get(row.provider);
      const fixture = fixtures.get(row.id);
      let session: ReplaySession | undefined;
      const target = routes.get(row.id);
      const evidence: Record<string, unknown> = { route: target };
      let capture: ScenarioResult | undefined;
      const started = new Date();
      try {
        if (!replay || !fixture || !target) throw new Error(unrouted.get(row.id) ?? "row has no replay route");
        const rejection = stack!.rejected.get(row.provider);
        if (rejection) {
          result.stage = "provider-setup";
          evidence.startupLogs = rejection.evidence;
          throw new Error(`gateway rejected the ${row.provider} provider configuration at startup; client not invoked`);
        }
        if (!admitted.has(row.id)) throw new Error("row is missing from the admitted gateway catalog");
        session = replay.activate(row.id, fixture);
        capture = await executeWireRow(row, result, evidence, { binary, baseURL: `${stack!.url}${routePrefix}`, token: stack!.token, modelID: target.modelID, signal });
      } catch (error) {
        addRowErrors(result, result.stage, [String(error)]);
      } finally {
        let cleanupError: string | undefined;
        try { if (session) replay!.deactivate(); }
        catch (error) { cleanupError = `deactivating replay: ${error}`; }
        if (capture) evidence.capture = capture;
        evidence.requestCount = session?.requestCount ?? 0;
        evidence.requests = session?.requests ?? [];
        await compareWireRow(result, session, signal, () => compareWireCapture(binary, row, capture, session?.requests ?? [], signal));
        if (cleanupError) addRowErrors(result, "harness", [cleanupError]);
        if (result.invoked) {
          try { evidence.gatewayLogs = await stack!.logs(started, new Date()); }
          catch (error) { addRowErrors(result, "harness", [`collecting gateway logs: ${error}`]); }
          if (result.errors.length && !stopped && !(await stack!.alive())) stopped = `gateway stack stopped while running ${row.id}`;
        }
      }
      return () => save(artifact, { result: { id: row.id, name: row.name, dir: row.dir, provider: row.provider, client: row.client, ...result }, ...evidence });
    }
    await runRows(rows, { signal, stage: "harness", attempt, record });
  } catch (error) {
    errors.push(String(error));
    if (error instanceof StackError) {
      try { save("stack-startup.json", { error: error.message, ...error.evidence }); }
      catch (saveError) { errors.push(`saving stack startup evidence: ${saveError}`); }
    }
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
    try { rmSync(buildDirectory, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
    if (signal.aborted) errors.push("ProviderWire run canceled");
  }
  return { metadata, errors };
}

export async function executeWireRow(row: Row, result: Execution<Stage>, evidence: Record<string, unknown>, {
  binary, baseURL, token, modelID, signal,
}: { binary: string; baseURL: string; token: string; modelID: string; signal: AbortSignal }) {
  const input = { operation: "execute", directory: row.dir, testCase: row, baseURL, token, modelID };
  const options = { input, timeout: clientTimeout, signal };
  const capture = row.client === "go"
    ? await invokeWireDriver(result, evidence, binary, [], options)
    : await invokeWireDriver(result, evidence, process.execPath, ["--import", "tsx", join(tools, "gateway-typescript.mts")], { ...options, cwd: tools });
  if (row.client === "go" && row.provider === "openai") {
    capture.chunks = normalizeOpenAIApprovalToolCallIds(row.provider, capture.chunks.map(createSourceIdNormalizer()));
  }
  result.stage = "comparison";
  return capture;
}

export function compareWireCapture(binary: string, row: Row, capture: ScenarioResult | undefined, requests: ReplaySession["requests"], signal: AbortSignal) {
  const input = { operation: "compare", testCase: row, result: capture ?? { chunks: [], usage: [], object: null }, requests, gateway: true };
  return command(binary, [], { input, signal });
}

export async function compareWireRow(
  result: Pick<RowResult, "errors" | "outcome" | "stage">, session: ReplaySession | undefined,
  signal: AbortSignal, compare: () => Promise<string>,
) {
  if (!signal.aborted && result.outcome !== "not-executed") {
    try { addRowErrors(result, "comparison", parseComparisonErrors(await compare())); }
    catch (error) { addRowErrors(result, "harness", [`comparison failed: ${error}`]); }
  } else if (signal.aborted && !result.errors.length) {
    addRowErrors(result, result.stage, ["run canceled before comparison"]);
  }
  if (session) addRowErrors(result, "harness", replayRequestErrors(session));
}

export async function invokeWireDriver(
  result: Pick<RowResult, "invoked" | "outcome" | "stage">, evidence: Record<string, unknown>,
  file: string, args: string[], options?: Parameters<typeof command>[2],
) {
  result.stage = "execution";
  const output = await invokeClient(result, file, args, options);
  result.stage = "harness";
  try { return readWireCapture(output); }
  catch (error) {
    evidence.driverOutput = output.slice(0, 64 * 1024);
    throw error;
  }
}

export function readWireCapture(output: string): ScenarioResult {
  const capture: unknown = JSON.parse(output);
  if (capture === null || typeof capture !== "object" ||
      !("chunks" in capture) || !Array.isArray(capture.chunks) ||
      !("usage" in capture) || !Array.isArray(capture.usage)) throw new Error("invalid client capture");
  return { ...capture, chunks: capture.chunks, usage: capture.usage, object: "object" in capture ? capture.object : null };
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
    sourceRevision: (await command("git", ["rev-parse", "HEAD"], { cwd: repository })).trim(),
    checkoutStatus: await command("git", ["status", "--short"], { cwd: repository }),
    goVersion: (await command("go", ["version"])).trim(),
    host: { platform: process.platform, architecture: process.arch, nodeVersion: process.version },
    grafanaImage: { requested: image, id: imageInfo.Id, digests: imageInfo.RepoDigests, platform: imageInfo.Os, architecture: imageInfo.Architecture },
    plugin: {
      directory: pluginDirectory,
      backend: `gpx_aigateway_linux_${architecture}`,
      sourceBackendSHA256: await fileSHA256(backend),
      sourceRevision: existsSync(revision) ? readFileSync(revision, "utf8").trim() : undefined,
      backendModules: await command("go", ["version", "-m", backend]),
    },
  };
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
