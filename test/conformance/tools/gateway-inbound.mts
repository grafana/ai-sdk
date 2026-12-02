import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { inboundScenarios as chatScenarios, type InboundScenario as ChatScenario, type DriverInput } from "./gateway-inbound-scenarios.mts";
import { messagesScenarios } from "./gateway-messages-scenarios.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { replayAdapter, startReplayServer, type ReplaySession } from "./replay.mts";

const inboundScenarios = [...chatScenarios, ...messagesScenarios];
type InboundScenario = ChatScenario | typeof messagesScenarios[number];
type Driver = InboundScenario["drivers"][number];
const isGo = (driver: Driver) => driver.endsWith("-go");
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
    if (rows.some(row => isGo(row.driver))) {
      const driverStarted = performance.now();
      await command("go", ["build", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => (await command("go", ["version", "-m", join(binaries, name)], { signal }))
      .split("\n").slice(1).filter(line => /^\s*(path|mod|dep|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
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
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let capture: unknown;
    let reference: { fixture: string; capture?: unknown; requests?: unknown } | undefined;
    const timings: Record<string, number> = {};
    let credentialMatched = false;
    let hostLogs: (() => string) | undefined;
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    try {
      signal.throwIfAborted();
      const fixture = contract.fixture();
      replay = await startReplayServer(contract.provider);
      session = replay.activate(identity.id, fixture, headers => {
        contract.checkHeaders(headers, key);
        credentialMatched = true;
      });
      timings.fixtureStartupMs = performance.now() - started;
      const catalog = stringify({
        providers: {
          replay: { type: contract.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + replayAdapter(contract.provider).basePath },
        },
        models: {
          "public/conformance": { name: "Conformance", primary: { provider: "replay", model: contract.model }, aliases: [contract.alias] },
        },
      });
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal });
      hostLogs = host.logs;
      timings.hostStartupMs = performance.now() - hostStarted;
      result.failedStage = "client-invocation";
      const mountedMessages = contract.inboundAPI === "anthropic-messages";
      const clientStarted = performance.now();
      capture = await invoke({
        baseURL: mountedMessages ? host.namespaceURL : host.url, token, model: contract.alias, prompt: contract.prompt,
      });
      const routePrefix = new URL(host.namespaceURL).pathname;
      timings.clientMs = performance.now() - clientStarted;
      result.invoked = true;
      result.outcome = "failed";
      const runningHost = host;
      host = undefined;
      let cleanupError: unknown;
      try { await runningHost.close(); }
      catch (error) { cleanupError = error; }
      try {
        result.failedStage = "native-request";
        if (session.errors.length) throw new Error(session.errors.join("; "));
        contract.checkRequests(session.requests);
        result.failedStage = "sdk-outcome";
        contract.checkOutcome(capture, routePrefix);
        if ("reference" in contract && contract.reference) {
          result.failedStage = "native-reference";
          const started = performance.now();
          reference = { fixture: contract.reference.path };
          replay.deactivate();
          const direct = replay.activate(identity.id + "/native-reference", fixture, headers => {
            if (headers.authorization !== `Bearer ${key}` || headers["x-api-key"]) throw new Error("invalid direct SDK credential");
          });
          try {
            reference.capture = await invoke({ baseURL: replay.url, token: key, model: contract.model, prompt: contract.prompt });
            if (direct.errors.length) throw new Error(direct.errors.join("; "));
            if (direct.requests.length !== 1) throw new Error("expected one direct native request");
            contract.reference.check(capture, reference.capture);
          } finally {
            reference.requests = direct.requests;
            timings.nativeReferenceMs = performance.now() - started;
          }
        }
        result.failedStage = null;
      } catch (error) {
        result.errors.push(String(error));
      }
      if (cleanupError) {
        result.failedStage ??= "cleanup";
        result.errors.push(String(cleanupError));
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
      if (replay) {
        replay.deactivate();
        await cleanup(replay.close);
        if (replay.stray.length) {
          result.failedStage ??= "native-request";
          result.errors.push(...replay.stray);
        }
      }
    }
    if (!result.errors.length) result.outcome = "passed";
    timings.totalMs = performance.now() - started;
    save(result.artifact!, {
      result, timings, capture, reference,
      requests: session?.requests ?? [], credentialMatched,
      ...(result.errors.length && hostLogs ? { hostLogs: hostLogs() } : {}),
    });
    return result;

    async function invoke(input: DriverInput): Promise<unknown> {
      const options = { input: { ...input, scenario: contract.id, driver }, signal, timeout: 20_000, cwd: tools };
      const script = driver === "anthropic-node" ? "gateway-messages-node.mts" : "gateway-chat-node.mts";
      const raw = isGo(driver) ? await command(driverFile, [], options)
        : await command(process.execPath, ["--import", "tsx", join(tools, script)], options);
      const capture: unknown = JSON.parse(raw);
      if (!capture || typeof capture !== "object" || !("completed" in capture)) throw new Error("invalid SDK driver capture");
      return capture;
    }
  }
}
