import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { parseArgs } from "node:util";
import { chatAPI, chatExpectedFile, checkBackendBearer, checkChatCapture, discoverChatCases, loadChatCase, verifyChatReferenceVersion, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import { runInboundExchanges, type InboundExchange } from "./gateway-inbound-exchanges.mts";
import { checkMessagesCredential, checkMessagesNativeRequests, discoverMessagesCases, loadMessagesCase, messagesAPI, messagesExpectedFile,
  observeMessagesCapture, verifyMessagesReferenceVersion, type MessagesExpectation } from "./gateway-messages-fixtures.mts";
import { replayRequestErrors, startReplayServer, type ReplayFixture } from "./replay.mts";
import type { TestCase } from "./common.mts";

const tools = import.meta.dirname;

async function observeDirect(tc: TestCase, fixture: ReplayFixture, requests: readonly Record<string, unknown>[], messages: boolean, signal: AbortSignal) {
  const token = `direct-${randomUUID()}`;
  const replay = await startReplayServer(tc.provider, undefined, req => {
    if (messages) checkMessagesCredential(req.headers, token, true);
    else checkBackendBearer(req.headers, token);
  });
  const session = replay.activate(tc.name, fixture);
  const exchanges: InboundExchange[] = [];
  const errors: string[] = [];
  try {
    const baseURL = messages ? replay.url : `${replay.url}/v1/`;
    await runInboundExchanges({ driver: messages ? "anthropic-node" : "openai-node", tools, signal,
      input: { baseURL, token, request: requests[0] }, requests, exchanges });
  } catch (error) {
    errors.push(String(error));
  } finally {
    try { await replay.close(); }
    catch (error) { errors.push(String(error)); }
  }
  errors.push(...replayRequestErrors(session), ...replay.stray);
  if (errors.length) throw new Error(errors.join("; ").replaceAll(token, "<redacted>"));
  assert.equal(session.requestCount, requests.length, "expected one native request per direct SDK exchange");
  const nativeRequests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
  return { captures: exchanges.map(exchange => exchange.capture), nativeRequests };
}

export async function generateChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string, signal: AbortSignal): Promise<ChatExpectation> {
  const { captures: [capture], nativeRequests: [nativeRequest] } = await observeDirect(recording.tc, recording.fixture, [recording.referenceRequest], false, signal);
  assert.deepEqual(nativeRequest, recording.recorded, "official SDK request differs from the explicit recorded Chat request contract");
  checkChatCapture(capture);
  return { reference: { client: "openai-node", version }, inputs: recording.inputs, capture, nativeRequest };
}

export async function generateMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string, signal: AbortSignal): Promise<MessagesExpectation> {
  const { captures, nativeRequests } = await observeDirect(recording.tc, recording.fixture, recording.requests, true, signal);
  checkMessagesNativeRequests(nativeRequests, recording.recorded, recording.recorded, true);
  return { reference: { client: "anthropic-node", version }, inputs: recording.inputs, nativeRequests,
    captures: captures.map(value => observeMessagesCapture(value, recording.fixture.unary, "", recording.model, recording.model)) };
}

function saveExpectation(tc: TestCase, filename: string, expected: ChatExpectation | MessagesExpectation, check = false) {
  const file = join(tc.dir, filename);
  const generated = JSON.stringify(expected, null, 2) + "\n";
  if (check) assert.equal(readFileSync(file, "utf8"), generated, `stale direct SDK expectation: ${tc.name}`);
  else {
    const directory = mkdtempSync(join(tc.dir, ".inbound-generate-"));
    try {
      const pending = join(directory, filename);
      writeFileSync(pending, generated);
      renameSync(pending, file);
    } finally {
      rmSync(directory, { force: true, recursive: true });
    }
  }
  console.log(`${check ? "verified" : "generated"}: ${tc.name}`);
}

async function main() {
  const { values } = parseArgs({ options: { check: { type: "boolean" }, scenario: { type: "string" }, "inbound-api": { type: "string" } } });
  const api = values["inbound-api"] ?? chatAPI;
  const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
  const matches = (tc: TestCase) => values.scenario === undefined || tc.name === values.scenario;
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  if (api === chatAPI) {
    const version = deps.openai;
    verifyChatReferenceVersion(version);
    const cases = discoverChatCases(dirname(tools)).filter(matches);
    assert.ok(cases.length, "no recorded Chat cases matched");
    for (const tc of cases) saveExpectation(tc, chatExpectedFile, await generateChatExpectation(loadChatCase(tc), version, controller.signal), values.check);
  } else if (api === messagesAPI) {
    const version = deps["@anthropic-ai/sdk"];
    verifyMessagesReferenceVersion(version);
    const selected = discoverMessagesCases(dirname(tools)).filter(matches);
    for (const tc of selected) if (tc.unsupported) console.log(`unsupported: ${tc.name}: ${tc.unsupported}`);
    const cases = selected.filter(tc => tc.unsupported === undefined);
    assert.ok(cases.length, "no supported recorded Messages cases matched");
    for (const tc of cases) saveExpectation(tc, messagesExpectedFile, await generateMessagesExpectation(loadMessagesCase(tc), version, controller.signal), values.check);
  } else throw new Error(`unsupported inbound API: ${api}`);
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
