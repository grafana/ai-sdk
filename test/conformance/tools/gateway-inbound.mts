import { randomUUID } from "node:crypto";
import { copyFileSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { reconcileIDs } from "./gateway-matrix.mts";
import { selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { inboundScenarios, type InboundScenario, type DriverInput } from "./gateway-inbound-scenarios.mts";
import { startCatalogProxy } from "./gateway-catalog-proxy.mts";
import { privateFailureMarker } from "./gateway-chat-platform.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { replayAdapter, replayRequestErrors, startReplayServer, type ReplaySession } from "./replay.mts";
import type { PreparedNativeBackend } from "./gateway-inbound-native.mts";

type Driver = InboundScenario["drivers"][number];
export interface InboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  contract: InboundScenario;
}

export async function captureInboundDriver(
  row: Pick<Result, "invoked" | "outcome">,
  file: string, args: string[], options?: Parameters<typeof command>[2],
) {
  const raw = await command(file, args, { ...options, onSpawn: () => {
    row.invoked = true;
    row.outcome = "failed";
  } });
  const capture: unknown = JSON.parse(raw);
  return capture;
}

export function checkInboundRequests(contract: InboundScenario, session: ReplaySession, native?: unknown) {
  const errors = replayRequestErrors(session);
  if (errors.length) throw new Error(errors.join("; "));
  contract.checkRequests(session.requests, native);
}

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
}

function inboundRowID(contract: InboundScenario, driver: Driver): string {
  return `inbound/${contract.id}/${contract.nativeBackend}/${driver}`;
}

export function registeredInboundIDs(): string[] {
  return inboundScenarios.flatMap(contract => contract.drivers.map(driver => inboundRowID(contract, driver)));
}

export function inboundInventory(pins: Record<Driver, string>): InboundRow[] {
  return inboundScenarios.flatMap(contract => contract.drivers.map(driver => ({
    id: inboundRowID(contract, driver),
    lane: "inbound",
    scenario: contract.id,
    driver,
    contract,
    client: driver,
    clientVersion: pins[driver],
    inboundAPI: contract.inboundAPI,
    nativeBackend: contract.nativeBackend,
    source: contract.source,
    host: contract.host,
  })));
}

const requiredChatRows = readFileSync(new URL("./gateway-chat-required-ids.txt", import.meta.url), "utf8")
  .trim().split("\n").map(id => ({ id }));

export function checkChatInventory(rows: readonly Pick<Identity, "id" | "inboundAPI">[]): string[] {
  return reconcileIDs(requiredChatRows, rows.filter(row => row.inboundAPI === "openai-chat-completions"));
}

export async function runInbound(
  rows: InboundRow[], gateway: string, tools: string, signal: AbortSignal,
  save: (path: string, value: unknown) => void, record: (row: Result) => void, protect: (secret: string) => void,
) {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-inbound-"));
  protect(binaries);
  const driverFile = join(binaries, "sdk-driver");
  const catalogBuild = rows.some(row => row.contract.catalog);
  protect(privateFailureMarker);
  const metadata: Record<string, unknown> = { host: "platform-test-host", image: null, buildMode: "race plugin/host; GOWORK=off" };
  const errors: string[] = [];
  let stage = "setup";
  try {
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    if (catalogBuild) {
      const catalogStarted = performance.now();
      await command("go", ["build", "-race", "-mod=readonly", "-tags=gatewaytest", "-o", join(binaries, "gateway-catalog"), "./pkg"],
        { cwd: gateway, signal, timeout: 180_000 });
      metadata.catalogPluginBuildMs = performance.now() - catalogStarted;
    }
    if (rows.some(row => row.driver === "openai-go")) {
      const driverStarted = performance.now();
      await command("go", ["build", "-race", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (catalogBuild) metadata.catalogPluginBuildInfo = await buildInfo("gateway-catalog");
    if (rows.some(row => row.driver === "openai-go")) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
    const overlapBinaries = process.env.GATEWAY_OVERLAP_BIN_DIR;
    if (overlapBinaries) {
      for (const binary of ["gateway", "plugin-host", "gateway-catalog", "sdk-driver"]) {
        copyFileSync(join(binaries, binary), join(overlapBinaries, binary));
      }
    }
    save("inbound-build.json", metadata);
    stage = "execution";
    for (const [index, row] of rows.entries()) {
      const { contract, driver, ...identity } = row;
      record(await attempt(identity, contract, driver, index));
    }
  } catch (error) {
    errors.push(String(error));
  } finally {
    try { rmSync(binaries, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
  }
  if (signal.aborted) errors.push("inbound run canceled");
  return { metadata, errors, stage };

  async function attempt(identity: Identity, contract: InboundScenario, driver: Driver, index: number): Promise<Result> {
    const result: Result = {
      ...identity, selector: selector(identity), invoked: false,
      outcome: "not-executed", failedStage: "setup", errors: [],
      artifact: `inbound-${index}.json`,
    };
    let backend: PreparedNativeBackend | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let proxy: Awaited<ReturnType<typeof startCatalogProxy>> | undefined;
    let capture: unknown;
    const timings: Record<string, number> = {};
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    const catalogKey = contract.catalog ? `catalog-${randomUUID()}` : undefined;
    if (catalogKey) protect(catalogKey);
    try {
      signal.throwIfAborted();
      backend = await prepareBackend(contract, identity.id, key, catalogKey);
      if (catalogKey) {
        const origin = backend.origins?.[0];
        if (!origin) throw new Error("missing native catalog fixture origin");
        proxy = await startCatalogProxy(driverFile, origin, join(binaries, `native-ca-${index}.pem`), catalogKey, signal);
      }
      timings.fixtureStartupMs = performance.now() - started;
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog: backend.catalog, token, key, signal,
        topology: contract.topology, plugin: catalogKey ? "gateway-catalog" : "gateway", proxy, abortObserver: backend.abortObserverURL });
      timings.hostStartupMs = performance.now() - hostStarted;
      result.failedStage = "client-invocation";
      const input: DriverInput = { baseURL: host.url, hostOrigin: host.origin, token, backendKey: key,
        model: contract.alias, prompt: contract.prompt, scenario: contract.id, disconnectURL: backend.disconnectURL, attemptsURL: backend.attemptsURL, catalogKey };
      const clientStarted = performance.now();
      const options = { input, signal, timeout: 20_000, cwd: tools };
      try {
        capture = driver === "openai-go" ? await captureInboundDriver(result, driverFile, [], options)
          : await captureInboundDriver(result, process.execPath, ["--import", "tsx", join(tools, "gateway-chat-node.mts")], options);
        if (!capture || typeof capture !== "object" || !("completed" in capture)) throw new Error("invalid SDK driver capture");
      } finally {
        timings.clientMs = performance.now() - clientStarted;
      }
    } catch (error) {
      result.errors.push(String(error));
    }
    const cleanupErrors: string[] = [];
    const cleanup = async (fn: () => Promise<void>) => {
      try { await fn(); }
      catch (error) { cleanupErrors.push(String(error)); }
    };
    backend?.beginCleanup?.();
    if (host) await cleanup(host.close);
    if (proxy) await cleanup(proxy.close);
    if (backend) await cleanup(backend.close);
    const stray = backend?.stray ?? [];
    if (stray.length) {
      if (!result.errors.length) result.failedStage = "native-request";
      result.errors.push(...stray);
    }
    const session = backend?.session;
    if (!result.errors.length && session) {
      try {
        result.failedStage = "native-request";
        checkInboundRequests(contract, session, backend?.evidence?.());
        result.failedStage = "sdk-outcome";
        contract.checkOutcome(capture);
        result.failedStage = null;
      } catch (error) {
        result.errors.push(String(error));
      }
    }
    if (cleanupErrors.length) {
      result.failedStage ??= "cleanup";
      result.errors.push(...cleanupErrors);
    }
    if (!result.errors.length) result.outcome = "passed";
    timings.totalMs = performance.now() - started;
    save(result.artifact!, {
      result, timings, capture, topology: contract.topology ?? "self-hosted", native: backend?.evidence?.(),
      requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [],
      nativeErrors: [...(session ? replayRequestErrors(session) : []), ...stray],
      credentialMatched: backend?.credentialMatched() ?? false,
      ...(result.errors.length && host ? { hostLogs: host.logs() } : {}),
    });
    return result;
  }
}

async function prepareBackend(contract: InboundScenario, id: string, key: string, catalogKey?: string): Promise<PreparedNativeBackend> {
  if (contract.prepareBackend) return contract.prepareBackend(key, catalogKey);

  const fixture = contract.fixture();
  const adapter = replayAdapter(contract.provider);
  let matches = 0;
  const replay = await startReplayServer(contract.provider, undefined, request => {
    contract.checkHeaders(request.headers, key);
    matches++;
  });
  const session = replay.activate(id, fixture);
  const catalog = stringify({
    providers: {
      replay: { type: contract.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + adapter.basePath },
    },
    models: {
      "public/conformance": { name: "Conformance", primary: { provider: "replay", model: contract.model }, aliases: [contract.alias] },
    },
  });
  return {
    catalog, session, stray: replay.stray,
    credentialMatched: () => matches > 0 && matches === session.requestCount,
    close: async () => {
      replay.deactivate();
      await replay.close();
    },
  };
}
