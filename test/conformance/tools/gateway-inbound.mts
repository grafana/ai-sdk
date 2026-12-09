import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import type { IncomingHttpHeaders } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { stringify } from "yaml";
import { chatAlias, chatAPI, checkBackendBearer, checkChatExchanges, discoverChatCases,
  loadChatCase, loadChatExpectation, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import type { RequestSnapshot, TestCase } from "./common.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { command, fileSHA256 } from "./gateway-runtime.mts";
import { rowResult, type Identity, type Result } from "./gateway-conformance-report.mts";
import { addRowErrors, invokeClient, runRows, type Execution } from "./gateway-row.mts";
import { runChatExchanges, verifyChatReferenceVersion, type ChatCapture, type DriverInput } from "./gateway-chat-client.mts";
import { replayAdapter, replayRequestErrors, startReplayServer, type ReplayFixture, type ReplaySession } from "./replay.mts";
import { verifyMessagesReferenceVersion } from "./gateway-messages-client.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkMessagesCredential, checkMountedMessagesExchanges, checkMountedMessagesRequests, discoverMessagesCases, loadMessagesCase, loadMessagesExpectation,
  messagesAPI, messagesAlias } from "./gateway-messages-fixtures.mts";
import { anthropicMessages, openAIChat } from "./official-profile.mts";

const catalogID = "public/conformance";
type Driver = { runtime: "go"; args: string[] } | { runtime: "node"; entry: string };
type Stage = "setup" | "client-invocation" | "native-request" | "sdk-outcome" | "cleanup";
type Host = Awaited<ReturnType<typeof startPlatformHost>>;
type Save = (path: string, value: unknown) => void;
type Target = { binaries: string; gateway: string; tools: string; signal: AbortSignal; save: Save; protect: (...secrets: string[]) => void };
type Invoke = (request: Record<string, unknown>) => Promise<unknown>;

interface Binding<Capture> {
  fixture: ReplayFixture;
  model: string;
  supportsStructuredOutputs?: boolean;
  reference: { client: string; version: string };
  inputs: Record<string, string>;
  referenceNativeRequest: RequestSnapshot | RequestSnapshot[];
  acquiredNativeRequest?: RequestSnapshot | RequestSnapshot[];
  checkCredential: (headers: IncomingHttpHeaders, key: string) => void;
  compareNative: (requests: RequestSnapshot[]) => Record<string, unknown> | void;
  execute: (invoke: Invoke) => Promise<Capture>;
  compareSDK: (capture: Capture, path: string) => void;
}

interface Protocol<Capture> {
  api: string;
  profile: string;
  alias: string;
  reference: string;
  clients: Record<string, Driver>;
  discover: (root: string) => TestCase[];
  verifyVersion: (version: string) => void;
  endpoint: (host: Host) => string;
  prepare: (tc: TestCase, version: string) => Binding<Capture>;
}

function chatProtocol(): Protocol<ChatCapture | ChatCapture[]> {
  return {
    api: chatAPI, profile: openAIChat.name, alias: chatAlias, reference: "openai-node",
    clients: { "openai-go": { runtime: "go", args: [] }, "openai-node": { runtime: "node", entry: "gateway-chat-node.mts" } },
    discover: discoverChatCases, verifyVersion: verifyChatReferenceVersion, endpoint: host => host.url,
    prepare(tc, version) {
      const recording = loadChatCase(tc, version);
      const expected = loadChatExpectation(recording, version);
      return {
        fixture: recording.fixture, model: recording.model, supportsStructuredOutputs: recording.supportsStructuredOutputs,
        reference: expected.reference, inputs: expected.inputs, referenceNativeRequest: expected.nativeRequest,
        checkCredential: checkBackendBearer,
        compareNative: requests => compareChatRequests(expected.nativeRequest, requests),
        execute: invoke => runChatExchanges(recording.config, { ...recording.request, model: chatAlias }, async request => await invoke(request) as ChatCapture),
        compareSDK(capture) {
          checkChatExchanges(recording.config, capture);
          assert.deepEqual(capture, expected.capture, "mounted SDK capture differs from direct reference");
        },
      };
    },
  };
}

function messagesProtocol(): Protocol<unknown> {
  return {
    api: messagesAPI, profile: anthropicMessages.name, alias: messagesAlias, reference: "anthropic-node",
    clients: { "anthropic-go": { runtime: "go", args: ["messages"] }, "anthropic-node": { runtime: "node", entry: "gateway-messages-node.mts" } },
    discover: discoverMessagesCases, verifyVersion: verifyMessagesReferenceVersion, endpoint: host => host.namespaceURL,
    prepare(tc, version) {
      const recording = loadMessagesCase(tc, version);
      const expected = loadMessagesExpectation(recording, version);
      return {
        fixture: recording.fixture, model: recording.model,
        reference: expected.reference, inputs: expected.inputs, referenceNativeRequest: expected.nativeRequest, acquiredNativeRequest: recording.nativeRequest,
        checkCredential: (headers, key) => checkMessagesCredential(headers, key, false, recording.protocol),
        compareNative: requests => ({ messageWireDifferences: checkMountedMessagesRequests(requests, recording.nativeRequest) }),
        execute: invoke => runMessagesExchanges(recording.config, { ...recording.request, model: messagesAlias }, invoke),
        compareSDK: (capture, path) => checkMountedMessagesExchanges(recording.config, capture, expected.capture, path, catalogID),
      };
    },
  };
}

export interface InboundRow extends Identity {
  lane: "inbound";
  profile: string;
  tc: TestCase;
  driver: Driver;
  verifyVersion: () => void;
  attempt: (target: Target, execution: Execution<Stage>, index: number) => Promise<() => void>;
}

export function inboundInventory(root: string, pins: Partial<Record<string, string>>): InboundRow[] {
  function rows<C>(protocol: Protocol<C>): InboundRow[] {
    const cases = protocol.discover(root);
    if (!cases.length) return [];
    const clients = Object.entries(protocol.clients);
    const referenceVersion = pins[protocol.reference];
    assert.ok(referenceVersion, `missing pin for required client ${protocol.reference}`);
    for (const [client] of clients) assert.ok(pins[client], `missing pin for required client ${client}`);
    return cases.flatMap(tc => clients.map(([client, driver]) => {
      const identity = {
        id: `inbound/${tc.name}/${protocol.api}/${client}`, lane: "inbound", scenario: tc.name, client,
        clientVersion: pins[client]!, inboundAPI: protocol.api, nativeBackend: protocol.api, source: "recorded", host: "platform-test-host",
      } as const;
      return { ...identity, profile: protocol.profile, tc, driver, verifyVersion: () => protocol.verifyVersion(referenceVersion),
        attempt: (target, execution, index) => attemptInbound(protocol, identity, tc, referenceVersion, driver, target, execution, index) };
    }));
  }
  return [...rows(chatProtocol()), ...rows(messagesProtocol())];
}

export async function captureInboundDriver(
  row: Pick<Result, "invoked" | "outcome">,
  file: string, args: string[], options?: Parameters<typeof command>[2],
): Promise<unknown> {
  return JSON.parse(await invokeClient(row, file, args, options));
}

function compareChatRequests(expected: ChatExpectation["nativeRequest"], requests: RequestSnapshot[]) {
  if (!Array.isArray(expected)) assert.equal(requests.length, 1, "expected one native Chat request");
  assert.deepEqual(Array.isArray(expected) ? requests : requests[0], expected, "translated native request differs from direct SDK reference");
}

function checkedRequests(session: ReplaySession) {
  const errors = replayRequestErrors(session);
  if (errors.length) throw new Error(errors.join("; "));
  return session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
}

export function checkInboundRequests(expected: ChatExpectation["nativeRequest"], session: ReplaySession) {
  compareChatRequests(expected, checkedRequests(session));
}

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).filter(line => /^\s*(path|mod|dep|=>|build\s+(vcs\.|GOOS=|GOARCH=|-race=))/.test(line));
}

export async function runInbound(
  rows: InboundRow[], { gateway, tools, signal, save, record, protect }: Omit<Target, "binaries"> & { record: (row: Result) => void },
) {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-inbound-"));
  protect(binaries);
  const metadata: Record<string, unknown> = { host: "platform-test-host", image: null, buildMode: "race plugin/host; GOWORK=off",
    platform: process.platform, architecture: process.arch, nodeVersion: process.version };
  const errors: string[] = [];
  let stage = "setup";
  try {
    for (const row of rows) row.verifyVersion();
    const started = performance.now();
    await command("bash", ["scripts/build-command-contract.sh", binaries], { cwd: gateway, signal, timeout: 300_000 });
    metadata.pluginHostBuildMs = performance.now() - started;
    const needsGo = rows.some(row => row.driver.runtime === "go");
    if (needsGo) {
      const driverStarted = performance.now();
      await command("go", ["build", "-mod=readonly", "-o", join(binaries, "sdk-driver"), "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
      metadata.goDriverBuildMs = performance.now() - driverStarted;
    }
    const buildInfo = async (name: string) => buildModuleEvidence(await command("go", ["version", "-m", join(binaries, name)], { signal }));
    metadata.pluginBuildInfo = await buildInfo("gateway");
    metadata.pluginSHA256 = await fileSHA256(join(binaries, "gateway"));
    metadata.hostBuildInfo = await buildInfo("plugin-host");
    metadata.hostSHA256 = await fileSHA256(join(binaries, "plugin-host"));
    if (needsGo) {
      metadata.goDriverBuildInfo = await buildInfo("sdk-driver");
      metadata.goDriverSHA256 = await fileSHA256(join(binaries, "sdk-driver"));
    }
    save("inbound-build.json", metadata);
    stage = "execution";
    await runRows(rows, { signal, stage: "setup",
      attempt: (row, execution, index) => row.attempt({ binaries, gateway, tools, signal, save, protect }, execution, index),
      record: (row, execution) => { record(rowResult(row, execution)); },
    });
  } catch (error) {
    errors.push(String(error));
  } finally {
    try { rmSync(binaries, { recursive: true, force: true }); }
    catch (error) { errors.push(`build directory cleanup: ${error}`); }
  }
  if (signal.aborted) errors.push("inbound run canceled");
  return { metadata, errors: errors.map(error => `${stage}: ${error}`) };
}

async function attemptInbound<C>(protocol: Protocol<C>, identity: Identity, tc: TestCase, version: string, driver: Driver,
  { binaries, gateway, tools, signal, save, protect }: Target, execution: Execution<Stage>, index: number,
) {
  const artifact = execution.artifact = `inbound-${index}.json`;
  let replay: Awaited<ReturnType<typeof startReplayServer>> | undefined;
  let session: ReplaySession | undefined;
  let host: Host | undefined;
  let capture: C | undefined;
  let binding: Binding<C> | undefined;
  let nativeEvidence: ReturnType<Binding<C>["compareNative"]>;
  const timings: Record<string, number> = {};
  let credentialMatched = false;
  const started = performance.now();
  const key = `backend-${randomUUID()}`;
  const token = `glsa_${randomUUID()}`;
  protect(key, token);
  try {
    const prepared = binding = protocol.prepare(tc, version);
    replay = await startReplayServer(tc.provider, undefined, request => {
      prepared.checkCredential(request.headers, key);
      credentialMatched = true;
    });
    session = replay.activate(identity.id, prepared.fixture);
    timings.fixtureStartupMs = performance.now() - started;
    const catalog = stringify({
      providers: { replay: {
        type: tc.provider, apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: replay.url + replayAdapter(tc.provider).basePath,
        ...(prepared.supportsStructuredOutputs !== undefined ? { supportsStructuredOutputs: prepared.supportsStructuredOutputs } : {}),
      } },
      models: { [catalogID]: { name: "Conformance", primary: { provider: "replay", model: prepared.model }, aliases: [protocol.alias] } },
    });
    const hostStarted = performance.now();
    host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal });
    timings.hostStartupMs = performance.now() - hostStarted;
    execution.stage = "client-invocation";
    const baseURL = protocol.endpoint(host);
    const clientStarted = performance.now();
    try {
      capture = await prepared.execute(async request => {
        const input: DriverInput = { baseURL, token, request };
        const options = { input, signal, timeout: 20_000, cwd: tools };
        const output = driver.runtime === "go"
          ? await captureInboundDriver(execution, join(binaries, "sdk-driver"), driver.args, options)
          : await captureInboundDriver(execution, process.execPath, ["--import", "tsx", join(tools, driver.entry)], options);
        if (!output || typeof output !== "object" || !("completed" in output)) throw new Error("invalid SDK driver capture");
        return output;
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
  if (session && binding) {
    try { nativeEvidence = binding.compareNative(checkedRequests(session)); }
    catch (error) { addRowErrors(execution, "native-request", [String(error)]); }
  }
  if (capture !== undefined && binding && host) {
    try { binding.compareSDK(capture, new URL(protocol.endpoint(host)).pathname); }
    catch (error) { addRowErrors(execution, "sdk-outcome", [String(error)]); }
  }
  addRowErrors(execution, "cleanup", cleanupErrors);
  timings.totalMs = performance.now() - started;
  return () => save(artifact, {
    result: rowResult(identity, execution), timings, capture,
    reference: binding?.reference, inputs: binding?.inputs, referenceNativeRequest: binding?.referenceNativeRequest,
    acquiredNativeRequest: binding?.acquiredNativeRequest, nativeEvidence,
    requestCount: session?.requestCount ?? 0, requests: session?.requests ?? [], credentialMatched,
    ...(execution.errors.length && host ? { hostLogs: host.logs() } : {}),
  });
}
