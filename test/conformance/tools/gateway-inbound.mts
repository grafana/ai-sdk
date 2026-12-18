import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { existsSync, mkdtempSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { rowResult, type Identity, type Result } from "./gateway-conformance-report.mts";
import { chatAlias, chatAPI, chatDrivers, checkBackendBearer, checkChatExchanges, discoverChatCases,
  loadChatCase, loadChatExpectation, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import type { Config, TestCase } from "./common.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { addRowErrors, invokeClient, measurePhase, runMatrix, type Execution, type RowTimings } from "./gateway-matrix.mts";
import { runChatExchanges, verifyChatReferenceVersion, type ChatCapture, type DriverInput } from "./gateway-chat-client.mts";
import { replayAdapter, replayRequestErrors, replayStreamingErrors, startReplayServer, type ReplayServer, type ReplaySession } from "./replay.mts";
import { firstEventLine } from "./gateway-driver-event.mts";
import { verifyMessagesReferenceVersion } from "./gateway-messages-client.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkMessagesCredential, checkMountedMessagesExchanges, checkMountedMessagesRequests, discoverMessagesCases, loadMessagesCase, loadMessagesExpectation,
  messagesAPI, messagesAlias, messagesDrivers, type MessagesExpectation } from "./gateway-messages-fixtures.mts";
import { checkAgentReplay, loadAgentEnrollment, replayAgentCapture } from "./gateway-agent-replay.mts";

type Driver = typeof chatDrivers[number] | typeof messagesDrivers[number];
type Stage = "setup" | "client-invocation" | "streaming" | "native-request" | "sdk-outcome" | "cleanup";
const firstEventTimeoutMs = 5_000;
interface SDKInboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  tc: TestCase;
  referenceVersion: string;
}

interface AgentInboundRow extends Identity {
  lane: "inbound";
  driver: "agent-http";
  recording: ReturnType<typeof loadAgentEnrollment>;
}

export type InboundRow = SDKInboundRow | AgentInboundRow;

export const inboundGoPrerequisiteTimeoutMs = 180_000;

export function buildInboundGoDriver(gateway: string, file: string, signal: AbortSignal) {
  return command("go", ["build", "-mod=readonly", "-o", file, "./test/conformance-driver"], {
    cwd: gateway, signal, timeout: inboundGoPrerequisiteTimeoutMs,
  });
}

export async function captureInboundDriver(
  row: Pick<Execution<string>, "invoked">,
  file: string, args: string[], { firstEvent, ...options }: Omit<NonNullable<Parameters<typeof invokeClient>[3]>, "onStdout"> & { firstEvent?: () => void } = {},
  capturedTurns?: unknown[],
) {
  let pending = firstEvent ? Buffer.from(firstEventLine) : undefined;
  let observed = false;
  const raw = await invokeClient(row, file, args, { ...options, onStdout(data) {
    if (!pending) return;
    const n = Math.min(pending.length, data.length);
    if (!pending.subarray(0, n).equals(data.subarray(0, n))) {
      pending = undefined;
      return;
    }
    pending = pending.subarray(n);
    if (!pending.length) {
      pending = undefined;
      observed = true;
      firstEvent?.();
    }
  } });
  const capture: unknown = JSON.parse(observed ? raw.slice(firstEventLine.length) : raw);
  capturedTurns?.push(capture);
  return capture;
}

export function checkInboundRequests(expected: ChatExpectation["nativeRequest"], session: ReplaySession) {
  const errors = replayRequestErrors(session);
  if (errors.length) throw new Error(errors.join("; "));
  const requests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
  if (!Array.isArray(expected)) assert.equal(requests.length, 1, "expected one native Chat request");
  assert.deepEqual(Array.isArray(expected) ? requests : requests[0], expected, "translated native request differs from direct SDK reference");
}

export function compareInboundEvidence(
  execution: Pick<Execution<Stage>, "errors" | "stage">,
  expected: ChatExpectation,
  config: Config,
  session: ReplaySession | undefined,
  capture: unknown,
) {
  if (session) {
    try { checkInboundRequests(expected.nativeRequest, session); }
    catch (error) { addRowErrors(execution, "native-request", [String(error)]); }
  }
  if (capture !== undefined) {
    try {
      checkChatExchanges(config, capture);
      assert.deepEqual(capture, expected.capture, "mounted SDK capture differs from direct reference");
    } catch (error) { addRowErrors(execution, "sdk-outcome", [String(error)]); }
  }
}

export function compareMessagesInboundEvidence(
  execution: Pick<Execution<Stage>, "errors" | "stage">,
  recording: ReturnType<typeof loadMessagesCase>, expected: MessagesExpectation, session: ReplaySession | undefined,
  capture: unknown, prefix: string,
) {
  let differences: ReturnType<typeof checkMountedMessagesRequests> | undefined;
  if (session) {
    try {
      const errors = replayRequestErrors(session);
      if (errors.length) throw new Error(errors.join("; "));
      differences = checkMountedMessagesRequests(session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body })),
        recording.nativeRequest);
    } catch (error) { addRowErrors(execution, "native-request", [String(error)]); }
  }
  if (capture !== undefined) {
    try { checkMountedMessagesExchanges(recording.config, capture, expected.capture, prefix, "public/conformance"); }
    catch (error) { addRowErrors(execution, "sdk-outcome", [String(error)]); }
  }
  return differences;
}

export async function closeInboundResources(
  execution: Pick<Execution<Stage>, "errors" | "stage">, timings: RowTimings,
  host: Pick<Awaited<ReturnType<typeof startPlatformHost>>, "close"> | undefined,
  replay: Pick<ReplayServer, "deactivate" | "close" | "stray"> | undefined,
) {
  const errors: string[] = [];
  const cleanup = async (fn: () => Promise<void>) => {
    try { await fn(); }
    catch (error) { errors.push(String(error)); }
  };
  if (host) await measurePhase(timings, "hostTeardownMs", () => cleanup(host.close));
  if (replay) {
    await measurePhase(timings, "replayTeardownMs", async () => {
      replay.deactivate();
      await cleanup(replay.close);
    });
    addRowErrors(execution, "native-request", replay.stray);
  }
  return errors;
}

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
}

export function inboundInventory(root: string, pins: Record<typeof chatDrivers[number], string> & Partial<Record<typeof messagesDrivers[number], string>>): InboundRow[] {
  const rows = (cases: TestCase[], api: string, drivers: readonly Driver[], reference: Driver): SDKInboundRow[] => {
    if (!cases.length) return [];
    for (const driver of [...drivers, reference]) assert.ok(pins[driver], `missing pin for required client ${driver}`);
    return cases.flatMap(tc => drivers.map(driver => ({
      id: `inbound/${tc.name}/${api}/${driver}`, lane: "inbound", scenario: tc.name, driver, tc, referenceVersion: pins[reference]!,
      client: driver, clientVersion: pins[driver]!, inboundAPI: api, nativeBackend: api, source: "recorded", host: "platform-test-host",
    })));
  };
  const agentRoot = join(root, "agents");
  const agentRows: AgentInboundRow[] = existsSync(agentRoot) ? readdirSync(agentRoot, { withFileTypes: true }).filter(entry => entry.isDirectory()).map(entry => {
    const recording = loadAgentEnrollment(join(agentRoot, entry.name));
    const { agent, version, api } = recording.capture.metadata;
    return { id: `inbound/${entry.name}/${agent}`, lane: "inbound", driver: "agent-http", scenario: entry.name, recording,
      client: agent, clientVersion: version, inboundAPI: api === "messages" ? messagesAPI : api === "chat" ? chatAPI : "openai-responses",
      nativeBackend: recording.capture.provider, source: "recorded", host: "platform-test-host",
      expectedFailures: recording.cases.flatMap(c => c.expectedFailure ? [{ name: c.name, issues: c.expectedFailure.issues }] : []),
    };
  }) : [];
  return [...rows(discoverChatCases(root), chatAPI, chatDrivers, "openai-node"),
    ...rows(discoverMessagesCases(root), messagesAPI, messagesDrivers, "anthropic-node"), ...agentRows];
}

function prepare(row: SDKInboundRow) {
  if (row.inboundAPI === messagesAPI) {
    const recording = loadMessagesCase(row.tc, row.referenceVersion);
    return { api: "messages" as const, recording, expected: loadMessagesExpectation(recording, row.referenceVersion), alias: messagesAlias };
  }
  const recording = loadChatCase(row.tc, row.referenceVersion);
  return { api: "chat" as const, recording, expected: loadChatExpectation(recording, row.referenceVersion), alias: chatAlias };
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
  let unavailable: string | undefined;
  let results: (InboundRow & Execution<Stage>)[] = [];
  let stage = "setup";
  try {
    for (const row of rows) {
      if (row.driver === "agent-http") continue;
      if (row.inboundAPI === messagesAPI) verifyMessagesReferenceVersion(row.referenceVersion);
      else verifyChatReferenceVersion(row.referenceVersion);
    }
    const started = performance.now();
    const build = ["bash", "scripts/build-command-contract.sh", binaries];
    const replayResponses = rows.some(row => row.driver === "agent-http" && row.recording.capture.provider === "openai");
    const [file, ...args] = replayResponses ? ["env", "GOFLAGS=-tags=gatewaytest", ...build] : build;
    await command(file, args, { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    const needsGo = rows.some(row => row.driver.endsWith("-go"));
    if (needsGo) {
      const driverStarted = performance.now();
      await buildInboundGoDriver(gateway, driverFile, signal);
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (needsGo) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
    save("inbound-build.json", metadata);
  } catch (error) {
    unavailable = String(error);
    errors.push(unavailable);
  }
  try {
    if (!unavailable) stage = "execution";
    const result = await runMatrix<InboundRow, Stage>(rows, {
      signal, stage: "setup", unavailable: () => unavailable, attempt,
      record: row => record(rowResult(row, row)),
    });
    results = result.rows;
    errors.push(...result.errors);
  } finally {
    try { rmSync(binaries, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
  }
  if (signal.aborted) errors.push("inbound run canceled");
  return { rows: results, metadata, errors, stage };

  async function attempt(row: InboundRow, execution: Execution<Stage>, index: number) {
    if (row.driver === "agent-http") {
      const artifact = `inbound-${index}.json`;
      execution.artifact = artifact;
      const observation = await replayAgentCapture(row.recording.capture, binaries, gateway, signal, () => {
        execution.stage = "client-invocation";
        execution.invoked = true;
      }, protect, row.recording.cases);
      addRowErrors(execution, "sdk-outcome", checkAgentReplay(row.recording.cases, observation));
      return (finished: InboundRow & Execution<Stage>) => save(artifact, { result: rowResult(finished, finished), observation,
        cases: row.recording.cases });
    }
    const { tc, driver, id } = row;
    const artifact = `inbound-${index}.json`;
    execution.artifact = artifact;
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let capture: unknown;
    let attemptFailure: { stage: Stage; error: string } | undefined;
    const capturedTurns: unknown[] = [];
    let prepared: ReturnType<typeof prepare> | undefined;
    let messageWireDifferences: ReturnType<typeof checkMountedMessagesRequests> | undefined;
    const timings: RowTimings = {};
    const credentialCheckResults: boolean[] = [];
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    try {
      signal.throwIfAborted();
      prepared = prepare(row);
      const { api, recording, alias } = prepared;
      const recordingToReplay = prepared;
      replay = await startReplayServer(tc.provider, undefined, request => {
        try {
          if (recordingToReplay.api === "messages") checkMessagesCredential(request.headers, key, false, recordingToReplay.recording.protocol);
          else checkBackendBearer(request.headers, key);
          credentialCheckResults.push(true);
        } catch (error) {
          credentialCheckResults.push(false);
          throw error;
        }
      });
      session = replay.activate(id, recording.fixture, firstEventTimeoutMs);
      timings.fixtureStartupMs = performance.now() - started;
      const catalog = stringify({
        providers: {
          replay: {
            type: tc.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + replayAdapter(tc.provider).basePath,
            ...(prepared.api === "chat" ? { supportsStructuredOutputs: prepared.recording.supportsStructuredOutputs } : {}),
          },
        },
        models: {
          "public/conformance": { name: "Conformance", primary: { provider: "replay", model: recording.model }, aliases: [alias] },
        },
      });
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal });
      timings.hostStartupMs = performance.now() - hostStarted;
      execution.stage = "client-invocation";
      const baseURL = api === "messages" ? host.namespaceURL : host.url;
      const mounted = { ...recording.request, model: alias };
      const clientStarted = performance.now();
      try {
        let exchange = 0;
        const invoke = async (request: Record<string, unknown>) => {
          const ordinal = ++exchange;
          const reportFirstEvent = request.stream === true;
          const input: DriverInput = { baseURL, token, request, reportFirstEvent };
          const firstEvent = reportFirstEvent ? () => session?.reportClientEvent?.(ordinal) : undefined;
          const options = { input, signal, timeout: 20_000, cwd: tools, timings, firstEvent };
          const script = api === "messages" ? "gateway-messages-node.mts" : "gateway-chat-node.mts";
          const output = driver.endsWith("-go")
            ? await captureInboundDriver(execution, driverFile, api === "messages" ? ["messages"] : [], options, capturedTurns)
            : await captureInboundDriver(execution, process.execPath, ["--import", "tsx", join(tools, script)], options, capturedTurns);
          if (!output || typeof output !== "object" || !("completed" in output)) throw new Error("invalid SDK driver capture");
          return output;
        };
        capture = api === "messages" ? await runMessagesExchanges(recording.config, mounted, invoke)
          : await runChatExchanges(recording.config, mounted, async request => await invoke(request) as ChatCapture);
      } finally {
        timings.clientMs = performance.now() - clientStarted;
      }
    } catch (error) {
      attemptFailure = { stage: execution.stage, error: String(error) };
    }
    const cleanupErrors = await closeInboundResources(execution, timings, host, replay);
    addRowErrors(execution, "streaming", replayStreamingErrors(session));
    if (attemptFailure) addRowErrors(execution, attemptFailure.stage, [attemptFailure.error]);
    if (prepared) {
      const { expected, recording } = prepared;
      const observed = capture ?? (capturedTurns.length ? Array.isArray(expected.capture) ? capturedTurns : capturedTurns[0] : undefined);
      const native = execution.invoked || session?.requestCount ? session : undefined;
      if (native || observed !== undefined) {
        const comparisonStarted = performance.now();
        if (prepared.api === "messages") {
          const prefix = host ? new URL(host.namespaceURL).pathname : "";
          messageWireDifferences = compareMessagesInboundEvidence(execution, prepared.recording, prepared.expected, native, observed, prefix);
        } else compareInboundEvidence(execution, prepared.expected, recording.config, native, observed);
        timings.comparisonMs = performance.now() - comparisonStarted;
      }
    }
    addRowErrors(execution, "cleanup", cleanupErrors);
    timings.totalMs = performance.now() - started;
    return (finished: InboundRow & Execution<Stage>) => save(artifact, {
      result: rowResult(finished, finished), timings, capture,
      reference: prepared?.expected.reference, inputs: prepared?.expected.inputs, referenceNativeRequest: prepared?.expected.nativeRequest,
      ...(prepared?.api === "messages" ? { acquiredNativeRequest: prepared.recording.nativeRequest, messageWireDifferences } : {}),
      requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [], streaming: session?.streaming,
      credentialMatched: credentialCheckResults.length > 0 &&
        credentialCheckResults.length === session?.requestCount && credentialCheckResults.every(Boolean),
      credentialCheckResults, ...(capture === undefined && capturedTurns.length ? { partialCaptures: capturedTurns } : {}),
      ...(finished.errors.length && host ? { hostLogs: host.logs() } : {}),
    });
  }
}
