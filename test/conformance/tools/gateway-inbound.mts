import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { reconcile } from "./gateway-matrix.mts";
import { selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { inboundScenarios as chatScenarios, type InboundScenario as ChatScenario, type DriverInput } from "./gateway-inbound-scenarios.mts";
import { messagesScenarios } from "./gateway-messages-scenarios.mts";
import { startCatalogProxy } from "./gateway-catalog-proxy.mts";
import { privateFailureMarker } from "./gateway-chat-platform.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { replayAdapter, startReplayServer } from "./replay.mts";
import type { RequestSnapshot } from "./common.mts";
import type { PreparedNativeBackend } from "./gateway-inbound-native.mts";

const inboundScenarios = [...chatScenarios, ...messagesScenarios];
type InboundScenario = ChatScenario | typeof messagesScenarios[number];
type Driver = InboundScenario["drivers"][number];
const isGo = (driver: Driver) => driver === "openai-go" || driver === "anthropic-go";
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

const requiredChatRows = readFileSync(new URL("./gateway-chat-required-ids.txt", import.meta.url), "utf8")
  .trim().split("\n").map(id => ({ id }));

export function checkChatInventory(rows: readonly Pick<Identity, "id" | "inboundAPI">[]): string[] {
  return reconcile(requiredChatRows, rows.filter(row => row.inboundAPI === "openai-chat-completions"));
}

const requiredMessagesRows = readFileSync(new URL("./gateway-messages-required-ids.txt", import.meta.url), "utf8")
  .trim().split("\n").map(id => ({ id }));

export function checkMessagesInventory(rows: readonly Pick<Identity, "id" | "inboundAPI">[]): string[] {
  return reconcile(requiredMessagesRows, rows.filter(row => row.inboundAPI === "anthropic-messages"));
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
    if (rows.some(row => isGo(row.driver))) {
      const driverStarted = performance.now();
      await command("go", ["build", "-race", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => (await command("go", ["version", "-m", join(binaries, name)], { signal }))
      .split("\n").slice(1).filter(line => /^\s*(path|mod|dep|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (catalogBuild) metadata.catalogPluginBuildInfo = await buildInfo("gateway-catalog");
    if (rows.some(row => isGo(row.driver))) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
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
    let proxy: Awaited<ReturnType<typeof startCatalogProxy>> | undefined;
    let capture: unknown;
    let reference: { fixture: string; capture?: unknown; requests?: RequestSnapshot[] } | undefined;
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
        topology: contract.topology, plugin: catalogKey ? "gateway-catalog" : "gateway", proxy });
      hostLogs = host.logs;
      timings.hostStartupMs = performance.now() - hostStarted;
      result.failedStage = "client-invocation";
      const baseURL = contract.inboundAPI === "anthropic-messages" ? host.namespaceURL : host.url;
      const input: DriverInput = { baseURL, hostOrigin: host.origin, token, backendKey: key,
        model: contract.alias, prompt: contract.prompt, scenario: contract.id, disconnectURL: backend.disconnectURL, catalogKey };
      const routePrefix = new URL(host.namespaceURL).pathname;
      const clientStarted = performance.now();
      capture = await invoke(input);
      timings.clientMs = performance.now() - clientStarted;
      result.invoked = true;
      result.outcome = "failed";
      const runningHost = host;
      host = undefined;
      const cleanupErrors: string[] = [];
      const runningProxy = proxy;
      proxy = undefined;
      for (const close of [runningHost.close, ...(runningProxy ? [runningProxy.close] : []), closeBackend]) {
        try { await close(); }
        catch (error) { cleanupErrors.push(String(error)); }
      }
      try {
        result.failedStage = "native-request";
        if (backend.session.errors.length) throw new Error(backend.session.errors.join("; "));
        contract.checkRequests(backend.session.requests, backend.evidence?.());
        result.failedStage = "sdk-outcome";
        contract.checkOutcome(capture, routePrefix);
        if ("reference" in contract && contract.reference) {
          result.failedStage = "native-reference";
          const started = performance.now();
          reference = { fixture: contract.reference.path };
          const replay = await startReplayServer(contract.provider);
          try {
            const direct = replay.activate(identity.id + "/native-reference", contract.fixture(), headers => {
              if (headers.authorization !== `Bearer ${key}` || headers["x-api-key"]) throw new Error("invalid direct SDK credential");
            });
            reference.requests = direct.requests;
            reference.capture = await invoke({ baseURL: replay.url, token: key, model: contract.model, prompt: contract.prompt, scenario: contract.id });
            if (direct.errors.length) throw new Error(direct.errors.join("; "));
            if (direct.requests.length !== 1) throw new Error("expected one direct native request");
            contract.reference.check(capture, reference.capture);
          } finally {
            replay.deactivate();
            await replay.close();
            if (replay.stray.length) throw new Error(replay.stray.join("; "));
            timings.nativeReferenceMs = performance.now() - started;
          }
        }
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
      if (proxy) await cleanup(proxy.close);
      await cleanup(closeBackend);
    }
    if (!result.errors.length) result.outcome = "passed";
    timings.totalMs = performance.now() - started;
    save(result.artifact!, {
      result, timings, capture, reference, topology: contract.topology ?? "self-hosted", native: backend?.evidence?.(),
      requests: backend?.session.requests ?? [], credentialMatched: backend?.credentialMatched() ?? false,
      ...(result.errors.length && hostLogs ? { hostLogs: hostLogs() } : {}),
    });
    return result;

    async function invoke(input: Pick<DriverInput, "baseURL" | "token" | "model" | "prompt" | "scenario">): Promise<unknown> {
      const options = { input: { ...input, driver }, signal, timeout: 20_000, cwd: tools };
      const script = driver === "anthropic-node" ? "gateway-messages-node.mts" : "gateway-chat-node.mts";
      const raw = isGo(driver) ? await command(driverFile, [], options)
        : await command(process.execPath, ["--import", "tsx", join(tools, script)], options);
      const observed: unknown = JSON.parse(raw);
      if (!observed || typeof observed !== "object" || !("completed" in observed)) throw new Error("invalid SDK driver capture");
      return observed;
    }
  }
}

async function prepareBackend(contract: InboundScenario, id: string, key: string, catalogKey?: string): Promise<PreparedNativeBackend> {
  if (contract.prepareBackend) return contract.prepareBackend(key, catalogKey);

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
