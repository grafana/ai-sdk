import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { chatAlias, chatAPI, chatDrivers, checkBackendBearer, checkChatCapture, discoverChatCases,
  loadChatCase, loadChatExpectation, mountedChatRequest, verifyChatReferenceVersion, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import { checkMessagesCredential, checkMessagesNativeRequests, checkMountedMessagesCapture, discoverMessagesCases,
  loadMessagesCase, loadMessagesExpectation, messagesAlias, messagesAPI, messagesDrivers, verifyMessagesReferenceVersion,
  type MessagesCase } from "./gateway-messages-fixtures.mts";
import { runInboundExchanges, type InboundDriver, type InboundExchange } from "./gateway-inbound-exchanges.mts";
import type { TestCase } from "./common.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command } from "./gateway-runtime.mts";
import { replayAdapter, replayRequestErrors, startReplayServer, type ReplaySession } from "./replay.mts";

export { captureInboundDriver } from "./gateway-inbound-exchanges.mts";

export type InboundRow = Identity & { lane: "inbound"; driver: InboundDriver; referenceVersion: string } & (
  { inboundAPI: typeof chatAPI; tc: TestCase } | { inboundAPI: typeof messagesAPI; tc: MessagesCase }
);

const catalogID = "public/conformance";

function prepareRecording(row: InboundRow) {
  if (row.inboundAPI === messagesAPI) {
    const recording = loadMessagesCase(row.tc);
    return { dialect: "messages" as const, recording, expected: loadMessagesExpectation(recording, row.referenceVersion),
      alias: messagesAlias, request: { ...recording.requests[0], model: messagesAlias }, requests: recording.requests };
  }
  const recording = loadChatCase(row.tc);
  return { dialect: "chat" as const, recording, expected: loadChatExpectation(recording, row.referenceVersion),
    alias: chatAlias, request: mountedChatRequest(recording), requests: [recording.request] };
}

export function checkInboundRequests(expected: ChatExpectation["nativeRequest"], session: ReplaySession) {
  const errors = replayRequestErrors(session);
  if (errors.length) throw new Error(errors.join("; "));
  assert.equal(session.requests.length, 1, "expected one native Chat request");
  const { method, path, headers, body } = session.requests[0];
  assert.deepEqual({ method, path, headers, body }, expected, "translated native request differs from direct SDK reference");
}

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
}

export function inboundInventory(root: string, pins: Record<InboundDriver, string>, messages = discoverMessagesCases(root)): InboundRow[] {
  for (const driver of [...chatDrivers, ...messagesDrivers]) assert.ok(pins[driver], `missing pin for required client ${driver}`);
  const identity = (tc: TestCase, inboundAPI: string, driver: InboundDriver) => ({
    id: `inbound/${tc.name}/${inboundAPI}/${driver}`, lane: "inbound" as const, scenario: tc.name,
    driver, client: driver, clientVersion: pins[driver], nativeBackend: inboundAPI, source: "recorded" as const, host: "platform-test-host" as const,
  });
  return [
    ...discoverChatCases(root).flatMap(tc => chatDrivers.map((driver): InboundRow => ({
      ...identity(tc, chatAPI, driver), tc, inboundAPI: chatAPI, referenceVersion: pins["openai-node"],
    }))),
    ...messages.filter(tc => tc.unsupported === undefined).flatMap(tc => messagesDrivers.map((driver): InboundRow => ({
      ...identity(tc, messagesAPI, driver), tc, inboundAPI: messagesAPI, referenceVersion: pins["anthropic-node"],
    }))),
  ];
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
    for (const version of new Set(rows.filter(row => row.inboundAPI === chatAPI).map(row => row.referenceVersion))) verifyChatReferenceVersion(version);
    for (const version of new Set(rows.filter(row => row.inboundAPI === messagesAPI).map(row => row.referenceVersion))) verifyMessagesReferenceVersion(version);
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    const goDriver = rows.some(row => row.driver.endsWith("-go"));
    if (goDriver) {
      const driverStarted = performance.now();
      await command("go", ["build", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    if (goDriver) metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
    save("inbound-build.json", metadata);
    stage = "execution";
    for (const [index, row] of rows.entries()) {
      record(await attempt(row, index));
    }
  } catch (error) {
    errors.push(String(error));
  } finally {
    try { rmSync(binaries, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
  }
  if (signal.aborted) errors.push("inbound run canceled");
  return { metadata, errors, stage };

  async function attempt(row: InboundRow, index: number): Promise<Result> {
    const { tc, driver, referenceVersion: _, ...identity } = row;
    const result: Result = {
      ...identity, selector: selector(identity), invoked: false,
      outcome: "not-executed", failedStage: "setup", errors: [],
      artifact: `inbound-${index}.json`,
    };
    let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
    let session: ReplaySession | undefined;
    let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
    const exchanges: InboundExchange[] = [];
    let prepared: ReturnType<typeof prepareRecording> | undefined;
    const timings: Record<string, number> = {};
    let credentialMatched = false;
    const started = performance.now();
    const key = `backend-${randomUUID()}`;
    const token = `glsa_${randomUUID()}`;
    protect(key);
    protect(token);
    try {
      signal.throwIfAborted();
      prepared = prepareRecording(row);
      const { recording, dialect, alias, request, requests } = prepared;
      replay = await startReplayServer(tc.provider, undefined, incoming => {
        if (dialect === "messages") checkMessagesCredential(incoming.headers, key, false);
        else checkBackendBearer(incoming.headers, key);
        credentialMatched = true;
      });
      session = replay.activate(identity.id, recording.fixture);
      timings.fixtureStartupMs = performance.now() - started;
      const catalog = stringify({
        providers: {
          replay: {
            type: tc.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + replayAdapter(tc.provider).basePath,
            ...(prepared.dialect === "chat" ? { supportsStructuredOutputs: prepared.recording.supportsStructuredOutputs } : {}),
          },
        },
        models: {
          [catalogID]: { name: "Conformance", primary: { provider: "replay", model: recording.model }, aliases: [alias] },
        },
      });
      const hostStarted = performance.now();
      host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal });
      timings.hostStartupMs = performance.now() - hostStarted;
      result.failedStage = "client-invocation";
      const baseURL = dialect === "messages" ? host.namespaceURL : host.url;
      const clientStarted = performance.now();
      try {
        await runInboundExchanges({ driver, driverFile, tools, signal, input: { baseURL, token, request }, requests, exchanges });
      } finally {
        result.invoked = exchanges.some(exchange => exchange.invoked);
        if (result.invoked) result.outcome = "failed";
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
    if (host) await cleanup(host.close);
    if (replay) {
      replay.deactivate();
      await cleanup(replay.close);
      if (replay.stray.length) {
        if (!result.errors.length) result.failedStage = "native-request";
        result.errors.push(...replay.stray);
      }
    }
    if (!result.errors.length && session && prepared && host) {
      try {
        result.failedStage = "native-request";
        if (prepared.dialect === "messages") {
          const errors = replayRequestErrors(session);
          if (errors.length) throw new Error(errors.join("; "));
          checkMessagesNativeRequests(session.requests, prepared.expected.nativeRequests, prepared.recording.recorded, false);
          result.failedStage = "sdk-outcome";
          assert.equal(exchanges.length, prepared.expected.captures.length, "one mounted SDK exchange required per Messages input");
          const prefix = new URL(host.namespaceURL).pathname;
          for (const [index, exchange] of exchanges.entries()) {
            checkMountedMessagesCapture(exchange.capture, prepared.expected.captures[index], prepared.recording.fixture.unary, prefix, catalogID);
          }
        } else {
          checkInboundRequests(prepared.expected.nativeRequest, session);
          result.failedStage = "sdk-outcome";
          const capture = exchanges[0]?.capture;
          checkChatCapture(capture);
          assert.deepEqual(capture, prepared.expected.capture, "mounted SDK capture differs from direct reference");
        }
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
      result, timings, capture: exchanges[0]?.capture, exchanges,
      reference: prepared?.expected.reference, inputs: prepared?.expected.inputs,
      requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [], credentialMatched,
      nativeErrors: [...(session ? replayRequestErrors(session) : []), ...(replay?.stray ?? [])],
      ...(result.errors.length && host ? { hostLogs: host.logs() } : {}),
    });
    return result;
  }
}
