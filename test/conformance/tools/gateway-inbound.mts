import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { rowResult, type Identity, type Result } from "./gateway-conformance-report.mts";
import { chatAlias, chatAPI, chatDrivers, checkBackendBearer, checkChatExchanges, discoverChatCases,
  loadChatCase, loadChatExpectation, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import { loadConfig, type Config, type TestCase } from "./common.mts";
import { saveCustomerCatalog, startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { addRowErrors, invokeClient, measurePhase, runMatrix, type Execution, type RowTimings } from "./gateway-matrix.mts";
import { runChatExchanges, verifyChatReferenceVersion, type ChatCapture, type DriverInput } from "./gateway-chat-client.mts";
import { chatSchemaErrors } from "./gateway-chat-schema.mts";
import { replayAdapter, replayRequestErrors, replayStreamingErrors, startReplayServer, type ReplayFixture, type ReplayServer, type ReplaySession } from "./replay.mts";
import { firstEventLine } from "./gateway-driver-event.mts";
import { replayDirect } from "./gateway-generate-inbound.mts";
import { compareSDKResults, publicCatalogModel, type CatalogMode } from "./gateway-sdk-result.mts";
import { messagesAPIVersion, messagesPath, verifyMessagesReferenceVersion } from "./gateway-messages-client.mts";
import { checkFieldProbe, checkProbeStreamTermination, checkRejectedProbe, nativeFieldRequests, roundTripHistory, type ProbeResponse } from "./gateway-request-probes.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkMessagesCredential, checkMountedMessagesExchanges, checkMountedMessagesRequests, discoverMessagesCases, loadMessagesCase, loadMessagesExpectation,
  messagesAPI, messagesAlias, messagesDrivers } from "./gateway-messages-fixtures.mts";

type Driver = typeof chatDrivers[number] | typeof messagesDrivers[number];
export const inboundStages = ["setup", "client-invocation", "streaming", "native-request", "sdk-outcome", "response-schema", "request-probe", "cleanup"] as const;
type Stage = typeof inboundStages[number];
const firstEventTimeoutMs = 5_000;
const missingMessagesStopSequence = {
  scenario: "anthropic/recorded/messages-stop-sequence",
  name: "messages-unary-matched-stop-sequence-missing",
  fixPR: 1300,
  difference: 'exchanges[0].result.stop_sequence: observed null; expected "END_BOOKMARK"',
};
export interface InboundRow extends Identity {
  lane: "inbound";
  driver: Driver;
  tc: TestCase;
  referenceVersion: string;
  catalog: CatalogMode;
  nativeFieldCases?: TestCase[];
}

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
    } catch (error) { addRowErrors(execution, "sdk-outcome", [String(error)]); }
  }
}

export function compareMessagesInboundEvidence(
  execution: Pick<Execution<Stage>, "errors" | "stage">,
  recording: ReturnType<typeof loadMessagesCase>, session: ReplaySession | undefined,
  capture: unknown, prefix: string, catalog: CatalogMode = "operator",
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
    try { checkMountedMessagesExchanges(recording.config, capture, prefix, catalog === "operator" ? publicCatalogModel : undefined); }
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
  const rows = (cases: TestCase[], api: string, drivers: readonly Driver[], reference: Driver): InboundRow[] => {
    if (!cases.length) return [];
    for (const driver of [...drivers, reference]) assert.ok(pins[driver], `missing pin for required client ${driver}`);
    const fieldCase = cases.find(tc => existsSync(join(tc.dir, "input.response.json"))) ?? cases[0];
    const operator: InboundRow[] = cases.flatMap(tc => drivers.map(driver => ({
      id: `inbound/${tc.name}/${api}/${driver}`, lane: "inbound", scenario: tc.name, driver, tc, referenceVersion: pins[reference]!, catalog: "operator",
      ...(tc === fieldCase && driver === reference && { nativeFieldCases: cases }),
      client: driver, clientVersion: pins[driver]!, inboundAPI: api, nativeBackend: api, source: "recorded", host: "platform-test-host",
    })));
    const prefix = api === chatAPI ? "chat" : "messages";
    const customer = operator.filter(row => row.scenario.endsWith(`/${prefix}-text`) &&
      ["input.chunks.txt", "input.sse"].some(file => existsSync(join(row.tc.dir, file))) ||
      row.scenario.endsWith(`/${prefix}-unary-history`) && existsSync(join(row.tc.dir, "input.response.json")));
    return [...operator, ...customer.map(({ nativeFieldCases: _, ...row }): InboundRow => ({
      ...row, id: `${row.id}/customer-key`, catalog: "customer-key",
    }))];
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
      if (row.inboundAPI === messagesAPI) verifyMessagesReferenceVersion(row.referenceVersion);
      else verifyChatReferenceVersion(row.referenceVersion);
    }
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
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
    const { tc, driver, id, nativeFieldCases, catalog } = row;
    const artifact = `inbound-${index}.json`;
    execution.artifact = artifact;
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    let baseURL: string | undefined;
    let capture: unknown;
    let directCapture: unknown;
    const probes: { name: string; input: Record<string, unknown>; status?: number; requests: unknown[];
      issue?: number; reason?: string; error?: string }[] = [];
    let probeMode: "round-trip" | "native-field" | undefined;
    let expectedSDKFailure: typeof missingMessagesStopSequence | undefined;
    let expectedSDKFailures: ReturnType<typeof compareSDKResults>["expectedFailures"] | undefined;
    let attemptFailure: { stage: Stage; error: string } | undefined;
    const capturedTurns: unknown[] = [];
    let prepared: ReturnType<typeof prepare> | undefined;
    let messageWireDifferences: ReturnType<typeof checkMountedMessagesRequests> | undefined;
    const timings: RowTimings = {};
    const credentialCheckResults: boolean[] = [];
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const savedKey = catalog === "customer-key" ? `customer-${randomUUID()}` : undefined;
    const backendKey = savedKey ?? key;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    if (savedKey) protect(savedKey);
    protect(token);
    try {
      signal.throwIfAborted();
      prepared = prepare(row);
      const { api, recording, alias } = prepared;
      const script = api === "messages" ? "gateway-messages-node.mts" : "gateway-chat-node.mts";
      const invoke = async (client: Pick<Execution<Stage>, "invoked">, input: DriverInput, mounted = false, firstEvent?: () => void) => {
        const options = { input, signal, timeout: 20_000, cwd: tools, firstEvent, ...(mounted && { timings }) };
        const output = driver.endsWith("-go")
          ? await captureInboundDriver(client, driverFile, api === "messages" ? ["messages"] : [], options, mounted ? capturedTurns : undefined)
          : await captureInboundDriver(client, process.execPath, ["--import", "tsx", join(tools, script)], options, mounted ? capturedTurns : undefined);
        if (!output || typeof output !== "object" || !("completed" in output)) throw new Error("invalid SDK driver capture");
        return output;
      };
      const runExchanges = (request: Record<string, unknown>, invoke: (request: Record<string, unknown>) => Promise<object>) =>
        api === "messages" ? runMessagesExchanges(recording.config, request, invoke)
          : runChatExchanges(recording.config, request, async request => await invoke(request) as ChatCapture);
      const directClient = { invoked: false };
      const recordingToReplay = prepared;
      const direct = await replayDirect(tc, recording.fixture, (headers, token) => {
        if (recordingToReplay.api === "messages") checkMessagesCredential(headers, token, true, recordingToReplay.recording.protocol);
        else checkBackendBearer(headers, token);
      }, (url, token) => runExchanges(recording.request, request => invoke(directClient, {
        baseURL: url + replayAdapter(tc.provider).basePath, token, request, full: true,
      })));
      directCapture = direct.capture;
      replay = await startReplayServer(tc.provider, undefined, request => {
        try {
          if (recordingToReplay.api === "messages") {
            if (probeMode === "native-field") {
              assert.ok(request.headers["x-api-key"] === backendKey, "unexpected Messages native request credential");
              assert.ok(request.headers.authorization === undefined, "unexpected Messages native authorization");
              assert.equal(request.headers["anthropic-version"], messagesAPIVersion, "unexpected Messages native version");
            } else checkMessagesCredential(request.headers, backendKey, false, recordingToReplay.recording.protocol);
          } else checkBackendBearer(request.headers, backendKey);
          if (!probeMode) credentialCheckResults.push(true);
        } catch (error) {
          if (!probeMode) credentialCheckResults.push(false);
          throw error;
        }
      });
      session = replay.activate(id, recording.fixture, firstEventTimeoutMs);
      timings.fixtureStartupMs = performance.now() - started;
      const backendURL = replay.url + replayAdapter(tc.provider).basePath;
      const provider = {
        type: tc.provider, baseURL: backendURL,
        ...(prepared.api === "chat" ? { supportsStructuredOutputs: prepared.recording.supportsStructuredOutputs || !!nativeFieldCases } : {}),
      };
      const models = {
        [publicCatalogModel]: { name: "Conformance", primary: { provider: "replay", model: recording.model }, aliases: [alias] },
      };
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, token, key, signal,
        catalog: stringify({ providers: { replay: { ...provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY" } }, models }),
        customEndpoint: savedKey ? backendURL : undefined,
      });
      const namespaceURL = savedKey ? await saveCustomerCatalog(host.namespaceURL, token, savedKey, { providers: { replay: provider }, models }, signal)
        : host.namespaceURL;
      timings.hostStartupMs = performance.now() - hostStarted;
      execution.stage = "client-invocation";
      const mountedBase = api === "messages" ? namespaceURL : `${namespaceURL}/v1/`;
      baseURL = mountedBase;
      const mounted = { ...recording.request, model: alias };
      const clientStarted = performance.now();
      try {
        let exchange = 0;
        capture = await runExchanges(mounted, request => {
          const ordinal = ++exchange;
          const reportFirstEvent = request.stream === true;
          const firstEvent = reportFirstEvent ? () => session?.reportClientEvent?.(ordinal) : undefined;
          return invoke(execution, { baseURL: mountedBase, token, request, reportFirstEvent, full: true, captureWire: api === "chat" }, true, firstEvent);
        });
      } finally {
        timings.clientMs = performance.now() - clientStarted;
      }
      execution.stage = "request-probe";
      const probeReplay = replay;
      probeReplay.deactivate();
      const probe = async (label: { name: string; request: Record<string, unknown>; issue?: number; reason?: string; rejected: boolean },
        fixture: ReplayFixture, responseIndex: number, send: () => Promise<ProbeResponse | undefined>,
        check: (response: ProbeResponse, native: ReplaySession) => void) => {
        const body = fixture.responses[responseIndex];
        assert.ok(body, "expected a recorded response for this probe exchange");
        const native = probeReplay.activate(`${id}/${label.name}`, {
          unary: fixture.unary, responses: label.rejected ? [] : [body],
          ...(!label.rejected && fixture.http && { http: [fixture.http[responseIndex]] }),
        });
        const { name, request: input, issue, reason } = label;
        let response: ProbeResponse | undefined;
        let error: string | undefined;
        try {
          try { response = await send(); }
          finally { probeReplay.deactivate(); }
          assert.ok(response?.status, "expected a client HTTP response");
          assert.deepEqual(replayRequestErrors(native), [], "invalid probe native request");
          assert.ok(native.requestCount <= 1, "probe sent extra native requests");
          check(response, native);
        } catch (failure) {
          error = String(failure);
          addRowErrors(execution, "request-probe", [`${name}${issue ? ` (#${issue})` : ""}: ${error}`]);
        }
        probes.push({ name, input, status: response?.status, requests: native.requests, issue, reason, error });
      };
      probeMode = "round-trip";
      for (const turn of roundTripHistory(api, direct.capture, direct.requests, recording.request.messages, alias)) {
        await probe({ ...turn, rejected: api === "chat", issue: api === "chat" ? 1330 : undefined }, recording.fixture, turn.index, async () => {
          const output = await invoke({ invoked: false }, {
            baseURL: mountedBase, token, request: turn.request, captureWire: api === "chat", verbatimHistory: true,
          }) as { wire?: { status: number; body: string }; requests?: { status: number }[] };
          if (api === "chat") {
            const wire = output.wire;
            return wire && { status: wire.status, errorBody: wire.status === 400 ? JSON.parse(Buffer.from(wire.body, "base64").toString("utf8")) : undefined };
          }
          return output.requests?.[0];
        }, (response, native) => {
          if (api === "chat") {
            checkRejectedProbe(api, response, native.requestCount);
          } else {
            assert.equal(response.status, 200, "mounted SDK did not accept verbatim Messages history");
            assert.ok(Array.isArray(recording.nativeRequest), "expected recorded native request for every exchange");
            checkMountedMessagesRequests(native.requests, recording.nativeRequest[turn.index]);
          }
        });
      }
      if (nativeFieldCases) {
        probeMode = "native-field";
        const candidates = nativeFieldCases.map(tc => ({ tc, config: loadConfig(tc.dir) }))
          .filter(({ config }) => config.model === recording.model && (config.stopWhenStepCount ?? 1) === 1 && !config.tools && !config.responseFormat);
        const textFixture = (unary: boolean) => {
          const match = candidates.find(({ config }) => (config.operation === "generate") === unary);
          assert.ok(match, `native field probes need a recorded ${unary ? "unary" : "streaming"} text response for ${recording.model}`);
          return api === "chat" ? loadChatCase(match.tc, row.referenceVersion).fixture : loadMessagesCase(match.tc, row.referenceVersion).fixture;
        };
        const unary = textFixture(true);
        const stream = textFixture(false);
        for (const { expectation, ...field } of nativeFieldRequests(api, alias, recording.model)) {
          const streaming = field.request.stream === true;
          await probe({ ...field, rejected: expectation.rejected, issue: "issue" in expectation ? expectation.issue : undefined,
            reason: "reason" in expectation ? expectation.reason : undefined }, streaming ? stream : unary, 0, async () => {
            const response = await fetch(mountedBase.replace(/\/$/, "") + (api === "chat" ? "/chat/completions" : messagesPath), {
              method: "POST", redirect: "error", signal: AbortSignal.any([signal, AbortSignal.timeout(15_000)]),
              headers: { authorization: `Bearer ${token}`, "content-type": "application/json",
                ...(api === "messages" && { "anthropic-version": messagesAPIVersion }) },
              body: JSON.stringify(field.request),
            });
            if (response.status === 400) return { status: response.status, errorBody: await response.json() };
            const bytes = await response.arrayBuffer();
            if (streaming && response.status === 200 && !expectation.rejected && !expectation.requestOnly) {
              checkProbeStreamTermination(api, response.headers.get("content-type"), Buffer.from(bytes));
            }
            return { status: response.status };
          }, (response, native) => checkFieldProbe(api, expectation, response, native.requests));
        }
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
          const prefix = baseURL ? new URL(baseURL).pathname : "";
          messageWireDifferences = compareMessagesInboundEvidence(execution, prepared.recording, native, observed, prefix, catalog);
        } else {
          compareInboundEvidence(execution, prepared.expected, recording.config, native, observed);
          for (const [i, turn] of capturedTurns.entries()) {
            const prefix = `Chat response schema, exchange ${i + 1}`;
            try {
              addRowErrors(execution, "response-schema", chatSchemaErrors(turn, !recording.fixture.unary).map(error => `${prefix}: ${error}`));
            } catch (error) {
              addRowErrors(execution, "response-schema", [`${prefix}: ${error}`]);
            } finally {
              if (turn && typeof turn === "object" && "wire" in turn) delete turn.wire;
            }
          }
        }
        if (observed !== undefined && directCapture !== undefined) {
          try {
            const comparison = compareSDKResults(observed, directCapture, prepared.api, driver.endsWith("-go"), catalog);
            const { differences } = comparison;
            expectedSDKFailures = comparison.expectedFailures;
            if (tc.name === missingMessagesStopSequence.scenario) {
              const index = differences.indexOf(missingMessagesStopSequence.difference);
              if (index < 0) differences.push(`expected failure did not reproduce: ${missingMessagesStopSequence.name}`);
              else {
                expectedSDKFailure = missingMessagesStopSequence;
                differences.splice(index, 1);
              }
            }
            addRowErrors(execution, "sdk-outcome", differences);
          } catch (error) { addRowErrors(execution, "sdk-outcome", [String(error)]); }
        }
        timings.comparisonMs = performance.now() - comparisonStarted;
      }
    }
    addRowErrors(execution, "cleanup", cleanupErrors);
    timings.totalMs = performance.now() - started;
    return (finished: InboundRow & Execution<Stage>) => save(artifact, {
      result: rowResult(finished, finished), catalog, timings, capture, directCapture, expectedSDKFailure, expectedSDKFailures, probes,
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
