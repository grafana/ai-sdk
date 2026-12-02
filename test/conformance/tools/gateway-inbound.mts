import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { inboundScenarios, type InboundScenario, type DriverInput } from "./gateway-inbound-scenarios.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { replayAdapter, startReplayServer } from "./replay.mts";
import type { PreparedNativeBackend } from "./gateway-inbound-native.mts";

type Driver = InboundScenario["drivers"][number];
export interface InboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  contract: InboundScenario;
}

export function inboundInventory(pins: Record<Driver, string>): InboundRow[] {
  return inboundScenarios.flatMap(contract => contract.drivers.map(driver => ({
    id: `inbound/${contract.id}/${contract.nativeBackend}/${driver}`,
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

export async function runInbound(
  rows: InboundRow[], gateway: string, tools: string, signal: AbortSignal,
  save: (path: string, value: unknown) => void, record: (row: Result) => void, protect: (secret: string) => void,
) {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-inbound-"));
  protect(binaries);
  const driverFile = join(binaries, "sdk-driver");
  const metadata: Record<string, unknown> = { host: "platform-test-host", image: null, buildMode: "race plugin/host; GOWORK=off" };
  const errors: string[] = [];
  let stage = "setup";
  try {
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    if (rows.some(row => row.driver === "openai-go")) {
      const driverStarted = performance.now();
      await command("go", ["build", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => (await command("go", ["version", "-m", join(binaries, name)], { signal }))
      .split("\n").slice(1).filter(line => /^\s*(path|mod|dep|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (rows.some(row => row.driver === "openai-go")) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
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
  return { metadata, errors, stage };

  async function attempt(identity: Identity, contract: InboundScenario, driver: Driver, index: number): Promise<Result> {
    const result: Result = {
      ...identity, selector: selector(identity), invoked: false,
      outcome: "not-executed", failedStage: "setup", errors: [],
      artifact: `inbound-${index}.json`,
    };
    let backend: PreparedNativeBackend | undefined;
    let backendClosed = false;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let capture: unknown;
    const timings: Record<string, number> = {};
    async function closeBackend() {
      if (!backend || backendClosed) return;
      backendClosed = true;
      await backend.close();
    }
    let hostLogs: (() => string) | undefined;
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    try {
      signal.throwIfAborted();
      backend = await prepareBackend(contract, identity.id, key);
      timings.fixtureStartupMs = performance.now() - started;
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog: backend.catalog, token, key, signal });
      hostLogs = host.logs;
      timings.hostStartupMs = performance.now() - hostStarted;
      result.failedStage = "client-invocation";
      const input: DriverInput = { baseURL: host.url, token, model: contract.alias, prompt: contract.prompt, scenario: contract.id };
      const clientStarted = performance.now();
      const options = { input, signal, timeout: 20_000, cwd: tools };
      const raw = driver === "openai-go" ? await command(driverFile, [], options)
        : await command(process.execPath, ["--import", "tsx", join(tools, "gateway-chat-node.mts")], options);
      timings.clientMs = performance.now() - clientStarted;
      capture = JSON.parse(raw);
      if (!capture || typeof capture !== "object" || !("completed" in capture)) throw new Error("invalid SDK driver capture");
      result.invoked = true;
      result.outcome = "failed";
      const runningHost = host;
      host = undefined;
      const cleanupErrors: string[] = [];
      for (const close of [runningHost.close, closeBackend]) {
        try { await close(); }
        catch (error) { cleanupErrors.push(String(error)); }
      }
      try {
        result.failedStage = "native-request";
        if (backend.session.errors.length) throw new Error(backend.session.errors.join("; "));
        contract.checkRequests(backend.session.requests);
        result.failedStage = "sdk-outcome";
        contract.checkOutcome(capture);
        result.failedStage = null;
      } catch (error) {
        result.errors.push(String(error));
      }
      if (cleanupErrors.length) {
        result.failedStage ??= "cleanup";
        result.errors.push(...cleanupErrors);
      }
    } catch (error) {
      result.errors.push(String(error));
    } finally {
      const cleanup = async (fn: () => Promise<void>) => {
        try { await fn(); }
        catch (error) {
          result.failedStage ??= "cleanup";
          result.errors.push(String(error));
        }
      };
      if (host) await cleanup(host.close);
      await cleanup(closeBackend);
    }
    if (!result.errors.length) result.outcome = "passed";
    timings.totalMs = performance.now() - started;
    save(result.artifact!, {
      result, timings, capture,
      requests: backend?.session.requests ?? [], credentialMatched: backend?.credentialMatched() ?? false,
      ...(result.errors.length && hostLogs ? { hostLogs: hostLogs() } : {}),
    });
    return result;
  }
}

async function prepareBackend(contract: InboundScenario, id: string, key: string): Promise<PreparedNativeBackend> {
  if (contract.prepareBackend) return contract.prepareBackend(key);

  const fixture = contract.fixture();
  const adapter = replayAdapter(contract.provider);
  const replay = await startReplayServer(contract.provider);
  let matches = 0;
  const session = replay.activate(id, fixture, headers => {
    contract.checkHeaders(headers, key);
    matches++;
  });
  const catalog = stringify({
    providers: {
      replay: { type: contract.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + adapter.basePath },
    },
    models: {
      "public/conformance": { name: "Conformance", primary: { provider: "replay", model: contract.model }, aliases: [contract.alias] },
    },
  });
  return {
    catalog, session,
    credentialMatched: () => matches > 0 && matches === session.requests.length,
    close: async () => {
      replay.deactivate();
      await replay.close();
      session.errors.push(...replay.stray);
    },
  };
}
