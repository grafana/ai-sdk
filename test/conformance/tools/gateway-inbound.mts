import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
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
import { addRowErrors, invokeClient, runMatrix, type Execution } from "./gateway-matrix.mts";
import { runChatExchanges, verifyChatReferenceVersion, type ChatCapture, type DriverInput } from "./gateway-chat-client.mts";
import { replayAdapter, replayRequestErrors, startReplayServer, type ReplaySession } from "./replay.mts";

type Driver = typeof chatDrivers[number];
type Stage = "setup" | "client-invocation" | "native-request" | "sdk-outcome" | "cleanup";
export interface InboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  tc: TestCase;
  referenceVersion: string;
}

export async function captureInboundDriver(
  row: Pick<Execution<string>, "invoked">,
  file: string, args: string[], options?: Parameters<typeof invokeClient>[3],
) {
  const raw = await invokeClient(row, file, args, options);
  const capture: unknown = JSON.parse(raw);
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

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
}

export function inboundInventory(root: string, pins: Record<Driver, string>): InboundRow[] {
  for (const driver of chatDrivers) assert.ok(pins[driver], `missing pin for required client ${driver}`);
  return discoverChatCases(root).flatMap(tc => chatDrivers.map(driver => ({
    id: `inbound/${tc.name}/${chatAPI}/${driver}`,
    lane: "inbound",
    scenario: tc.name,
    driver,
    tc,
    referenceVersion: pins["openai-node"],
    client: driver,
    clientVersion: pins[driver],
    inboundAPI: chatAPI,
    nativeBackend: chatAPI,
    source: "recorded",
    host: "platform-test-host",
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
  let unavailable: string | undefined;
  let results: (InboundRow & Execution<Stage>)[] = [];
  let stage = "setup";
  try {
    for (const version of new Set(rows.map(row => row.referenceVersion))) verifyChatReferenceVersion(version);
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    if (rows.some(row => row.driver === "openai-go")) {
      const driverStarted = performance.now();
      await command("go", ["build", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (rows.some(row => row.driver === "openai-go")) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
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

  async function attempt({ tc, driver, referenceVersion, id }: InboundRow, execution: Execution<Stage>, index: number) {
    const artifact = `inbound-${index}.json`;
    execution.artifact = artifact;
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let capture: unknown;
    const capturedTurns: unknown[] = [];
    let expected: ChatExpectation | undefined;
    let recording: ReturnType<typeof loadChatCase> | undefined;
    const timings: Record<string, number> = {};
    const credentialCheckResults: boolean[] = [];
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    try {
      signal.throwIfAborted();
      recording = loadChatCase(tc, referenceVersion);
      expected = loadChatExpectation(recording, referenceVersion);
      replay = await startReplayServer(tc.provider, undefined, request => {
        try {
          checkBackendBearer(request.headers, key);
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
            supportsStructuredOutputs: recording.supportsStructuredOutputs,
          },
        },
        models: {
          "public/conformance": { name: "Conformance", primary: { provider: "replay", model: recording.model }, aliases: [chatAlias] },
        },
      });
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal });
      timings.hostStartupMs = performance.now() - hostStarted;
      execution.stage = "client-invocation";
      const baseURL = host.url;
      const clientStarted = performance.now();
      try {
        capture = await runChatExchanges(recording.config, { ...recording.request, model: chatAlias }, async request => {
          const input: DriverInput = { baseURL, token, request };
          const options = { input, signal, timeout: 20_000, cwd: tools };
          const partial = driver === "openai-go" ? await captureInboundDriver(execution, driverFile, [], options)
            : await captureInboundDriver(execution, process.execPath, ["--import", "tsx", join(tools, "gateway-chat-node.mts")], options);
          capturedTurns.push(partial);
          if (!partial || typeof partial !== "object" || !("completed" in partial)) throw new Error("invalid SDK driver capture");
          return partial as ChatCapture;
        });
      } finally {
        timings.clientMs = performance.now() - clientStarted;
      }
    } catch (error) {
      addRowErrors(execution, execution.stage, [String(error)]);
    }
    const cleanupErrors: string[] = [];
    const cleanup = async (fn: () => Promise<void>) => {
      try { await fn(); }
      catch (error) { cleanupErrors.push(String(error)); }
    };
    if (host) await cleanup(host.close);
    if (replay) {
      replay.deactivate();
      await cleanup(replay.close);
      addRowErrors(execution, "native-request", replay.stray);
    }
    if (expected && recording) {
      const observed = capture ?? (capturedTurns.length ? Array.isArray(expected.capture) ? capturedTurns : capturedTurns[0] : undefined);
      compareInboundEvidence(execution, expected, recording.config,
        execution.invoked || session?.requestCount ? session : undefined, observed);
    }
    addRowErrors(execution, "cleanup", cleanupErrors);
    timings.totalMs = performance.now() - started;
    return (finished: InboundRow & Execution<Stage>) => save(artifact, {
      result: rowResult(finished, finished), timings, capture,
      reference: expected?.reference, inputs: expected?.inputs, referenceNativeRequest: expected?.nativeRequest,
      requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [],
      credentialMatched: credentialCheckResults.length > 0 &&
        credentialCheckResults.length === session?.requestCount && credentialCheckResults.every(Boolean),
      credentialCheckResults, ...(capture === undefined && capturedTurns.length ? { partialCaptures: capturedTurns } : {}),
      ...(finished.errors.length && host ? { hostLogs: host.logs() } : {}),
    });
  }
}
