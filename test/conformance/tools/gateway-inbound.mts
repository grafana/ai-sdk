import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { copyFileSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { rowResult, type Identity, type Result } from "./gateway-conformance-report.mts";
import { chatAlias, chatAPI, chatDrivers, checkBackendBearer, checkChatExchanges, discoverChatCases,
  loadChatCase, loadChatExpectation, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import type { Config, TestCase } from "./common.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { attemptResponses, responsesAPI, responsesGoModule } from "./gateway-responses-inbound.mts";
import { prepareResponsesReplayTLS } from "./gateway-responses-tls.mts";
import { runResponsesTerminals, type TerminalOptions, type TerminalRow } from "./gateway-responses-terminal-cases.mts";
import { command } from "./gateway-runtime.mts";
import { addRowErrors, invokeClient, measurePhase, runMatrix, type Execution, type RowTimings } from "./gateway-matrix.mts";
import { runChatExchanges, verifyChatReferenceVersion, type ChatCapture, type DriverInput } from "./gateway-chat-client.mts";
import { replayAdapter, replayRequestErrors, startReplayServer, type ReplayServer, type ReplaySession } from "./replay.mts";
import { verifyMessagesReferenceVersion } from "./gateway-messages-client.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkMessagesCredential, checkMountedMessagesExchanges, checkMountedMessagesRequests, discoverMessagesCases, loadMessagesCase, loadMessagesExpectation,
  messagesAPI, messagesAlias, messagesDrivers, type MessagesExpectation } from "./gateway-messages-fixtures.mts";

type Driver = typeof chatDrivers[number] | typeof messagesDrivers[number];
type Stage = "setup" | "client-invocation" | "native-request" | "sdk-outcome" | "cleanup";
export interface InboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  tc: TestCase;
  referenceVersion: string;
}

export const inboundGoPrerequisiteTimeoutMs = 180_000;

export function buildInboundGoDriver(gateway: string, file: string, signal: AbortSignal, responses = false) {
  const tags = responses ? [] : ["-tags=conformance_legacy"];
  return command("go", ["build", "-mod=readonly", ...tags, "-o", file, "./test/conformance-driver"], {
    cwd: gateway, signal, timeout: inboundGoPrerequisiteTimeoutMs,
  });
}

export async function captureInboundDriver(
  row: Pick<Execution<string>, "invoked">,
  file: string, args: string[], options?: Parameters<typeof invokeClient>[3], capturedTurns?: unknown[],
) {
  const raw = await invokeClient(row, file, args, options);
  const capture: unknown = JSON.parse(raw);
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
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=|-tags=))/.test(line));
}

export function inboundInventory(root: string, pins: Record<typeof chatDrivers[number], string> & Partial<Record<typeof messagesDrivers[number], string>>): InboundRow[] {
  const rows = (cases: TestCase[], api: string, drivers: readonly Driver[], reference: Driver): InboundRow[] => {
    if (!cases.length) return [];
    for (const driver of [...drivers, reference]) assert.ok(pins[driver], `missing pin for required client ${driver}`);
    return cases.flatMap(tc => drivers.map(driver => ({
      id: `inbound/${tc.name}/${api}/${driver}`, lane: "inbound", scenario: tc.name, driver, tc, referenceVersion: pins[reference]!,
      client: driver, clientVersion: pins[driver]!, inboundAPI: api, nativeBackend: api, source: "recorded", host: "platform-test-host",
    })));
  };
  return [...rows(discoverChatCases(root), chatAPI, chatDrivers, "openai-node"),
    ...rows(discoverMessagesCases(root), messagesAPI, messagesDrivers, "anthropic-node")];
}

function prepare(row: InboundRow) {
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
  requiredResponses?: { pins: TerminalOptions["pins"]; terminals: readonly TerminalRow[] },
) {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-inbound-"));
  protect(binaries);
  const driverFile = join(binaries, "sdk-driver");
  const metadata: Record<string, unknown> = { host: "platform-test-host", image: null, buildMode: "race plugin/host; GOWORK=off" };
  const errors: string[] = [];
  let unavailable: string | undefined;
  let responsesTLS: Awaited<ReturnType<typeof prepareResponsesReplayTLS>> | undefined;
  let results: (InboundRow & Execution<Stage>)[] = [];
  let stage = "setup";
  try {
    for (const row of rows) {
      if (row.inboundAPI === messagesAPI) verifyMessagesReferenceVersion(row.referenceVersion);
      else if (row.inboundAPI !== responsesAPI || row.driver === "openai-node") verifyChatReferenceVersion(row.referenceVersion);
    }
    const hasResponses = !!requiredResponses || rows.some(row => row.inboundAPI === responsesAPI);
    if (hasResponses) {
      responsesTLS = await prepareResponsesReplayTLS(binaries, signal);
      metadata.buildMode = "race plugin/host; gatewaytest trust for loopback Responses replay; GOWORK=off";
    }
    const needsGo = !!requiredResponses || rows.some(row => row.driver.endsWith("-go"));
    const responsesGo = requiredResponses?.pins["openai-go"] ?? rows.find(row => row.inboundAPI === responsesAPI && row.driver === "openai-go")?.clientVersion;
    const bundle = process.env.AI_GATEWAY_CI_BUILD_DIR;
    if (bundle) {
      const source = join(bundle, "binaries");
      const flavor = hasResponses ? "responses" : "legacy";
      const receipt = JSON.parse(readFileSync(join(source, "build.json"), "utf8"));
      const timings = receipt.timings?.[flavor];
      assert.ok(receipt.replayReady === true && Number.isFinite(timings?.pluginHostBuildMs) && Number.isFinite(timings?.goDriverBuildMs), "missing candidate replay build receipt");
      copyFileSync(join(source, flavor, "gateway"), join(binaries, "gateway"));
      copyFileSync(join(source, "race-plugin-host"), join(binaries, "plugin-host"));
      metadata.pluginHostBuildMs = timings.pluginHostBuildMs;
      if (needsGo) {
        copyFileSync(join(source, flavor, "sdk-driver"), driverFile);
        metadata.goDriverBuildMs = timings.goDriverBuildMs;
      }
    } else {
      const started = performance.now();
      await command("bash", ["scripts/build-command-contract.sh", binaries, ...(hasResponses ? ["--replay-tls"] : [])], { cwd: gateway, signal, timeout: 300_000 });
      metadata.pluginHostBuildMs = performance.now() - started;
      if (needsGo) {
        const driverStarted = performance.now();
        await buildInboundGoDriver(gateway, driverFile, signal, !!responsesGo);
        metadata.goDriverBuildMs = performance.now() - driverStarted;
      }
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (needsGo) {
      const goDriver = await buildInfo("sdk-driver");
      const responsesDep = goDriver.find(line => line.startsWith(`\tdep\t${responsesGoModule}\t`));
      if (responsesGo) {
        assert.ok(responsesDep?.startsWith(`\tdep\t${responsesGoModule}\t${responsesGo}\t`), "built Responses driver does not use the pinned OpenAI Go SDK");
      } else assert.equal(responsesDep, undefined, "built Chat and Messages driver unexpectedly includes the Responses SDK");
      metadata.goDriverBuildInfo = goDriver;
    }
    save("inbound-build.json", metadata);
  } catch (error) {
    unavailable = String(error);
    errors.push(unavailable);
  }
  try {
    if (!unavailable) stage = "execution";
    if (rows.length) {
      const result = await runMatrix<InboundRow, Stage>(rows, {
        signal, stage: "setup", unavailable: () => unavailable, attempt,
        record: row => record(rowResult(row, row)),
      });
      results = result.rows;
      errors.push(...result.errors);
    }
    if (requiredResponses?.terminals.length) await recordTerminalGroup(requiredResponses);
  } finally {
    try { rmSync(binaries, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
  }
  if (signal.aborted) errors.push("inbound run canceled");
  return { rows: results, metadata, errors, stage };

  async function recordTerminalGroup({ pins, terminals }: NonNullable<typeof requiredResponses>) {
    const artifact = "responses-terminals.json";
    try {
      assert.ok(!unavailable && responsesTLS, "Responses terminal group cannot start without the invocation-owned TLS build");
      const evidence = await runResponsesTerminals({ binaries, gateway, tools, driverFile, signal, tls: responsesTLS, pins, protect }, terminals);
      save(artifact, { started: true, ...evidence });
      for (const row of evidence.rows) errors.push(...row.errors.map(error => `${row.id}: ${error}`));
      errors.push(...evidence.errors);
    } catch (error) {
      errors.push(`Responses terminal group did not complete: ${String(error)}`);
      save(artifact, { started: false, rows: [], errors: [String(error)] });
    }
  }

  async function attempt(row: InboundRow, execution: Execution<Stage>, index: number) {
    const { tc, driver, id } = row;
    const artifact = `inbound-${index}.json`;
    execution.artifact = artifact;
    if (row.inboundAPI === responsesAPI && (row.driver === "openai-go" || row.driver === "openai-node")) {
      assert.ok(responsesTLS);
      return attemptResponses({ ...row, driver: row.driver }, execution, artifact, { binaries, gateway, tools, signal, driverFile, protect, save, tls: responsesTLS });
    }
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let capture: unknown;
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
      session = replay.activate(id, recording.fixture);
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
        const invoke = async (request: Record<string, unknown>) => {
          const input: DriverInput = { baseURL, token, request };
          const options = { input, signal, timeout: 20_000, cwd: tools, timings };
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
      addRowErrors(execution, execution.stage, [String(error)]);
    }
    const cleanupErrors = await closeInboundResources(execution, timings, host, replay);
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
      requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [],
      credentialMatched: credentialCheckResults.length > 0 &&
        credentialCheckResults.length === session?.requestCount && credentialCheckResults.every(Boolean),
      credentialCheckResults, ...(capture === undefined && capturedTurns.length ? { partialCaptures: capturedTurns } : {}),
      ...(finished.errors.length && host ? { hostLogs: host.logs() } : {}),
    });
  }
}
