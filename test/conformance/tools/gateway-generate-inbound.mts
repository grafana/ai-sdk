import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { ChatExpectation, loadChatCase } from "./gateway-inbound-scenarios.mts";
import type { MessagesExpectation, loadMessagesCase } from "./gateway-messages-fixtures.mts";
import { officialClientPin } from "./official-profile.mts";
import { replayRequestErrors, startReplayServer, type ReplayFixture } from "./replay.mts";
import type { IncomingHttpHeaders } from "node:http";
import type { TestCase } from "./common.mts";

export async function replayDirect<T>(tc: TestCase, fixture: ReplayFixture, credential: (headers: IncomingHttpHeaders, token: string) => void,
  run: (url: string, token: string) => Promise<T>) {
  const token = `direct-${randomUUID()}`;
  const replay = await startReplayServer(tc.provider, undefined, req => credential(req.headers, token));
  try {
    const session = replay.activate(tc.name, fixture);
    const capture = await run(replay.url, token);
    await replay.close();
    assert.deepEqual([...replayRequestErrors(session), ...replay.stray], []);
    const requests = session.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body }));
    assert.equal(requests.length, fixture.responses.length, "unexpected count of direct SDK requests");
    return { requests, capture };
  } catch (error) {
    throw new Error(String(error).replaceAll(token, "<redacted>"));
  } finally {
    await replay.close();
  }
}

export async function generateChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string, signal: AbortSignal): Promise<ChatExpectation> {
  const { captureChat, runChatExchanges } = await import("./gateway-chat-client.mts");
  const chat: typeof import("./gateway-inbound-scenarios.mts") = await import("./gateway-inbound-scenarios.mts");
  const { requests, capture } = await replayDirect(recording.tc, recording.fixture, chat.checkBackendBearer,
    (url, token) => runChatExchanges(recording.config, recording.request,
      request => captureChat({ baseURL: `${url}/v1/`, token, request }, signal)));
  const nativeRequest = Array.isArray(recording.nativeRequest) ? requests : requests[0];
  assert.deepEqual(nativeRequest, recording.nativeRequest, "official SDK request differs from the explicit reference request projection");
  chat.checkChatExchanges(recording.config, capture);
  assert.deepEqual(capture, recording.observedSDK, "independent direct replay differs from the observed live SDK result");
  return { reference: { client: "openai-node", version }, inputs: recording.inputs, capture, nativeRequest };
}

export async function generateMessagesExpectation(recording: ReturnType<typeof loadMessagesCase>, version: string, signal: AbortSignal): Promise<MessagesExpectation> {
  const { captureMessages } = await import("./gateway-messages-client.mts");
  const { runMessagesExchanges } = await import("./gateway-messages-continuation.mts");
  const { checkDirectMessagesExchanges, checkMessagesCredential, directMessagesRequest } = await import("./gateway-messages-fixtures.mts");
  const { requests, capture: actual } = await replayDirect(recording.tc, recording.fixture,
    (headers, token) => checkMessagesCredential(headers, token, true, recording.protocol),
    (baseURL, token) => runMessagesExchanges(recording.config, recording.request, request => captureMessages({ baseURL, token, request }, signal)));
  const nativeRequest = recording.fixture.responses.length === 1 ? requests[0] : requests;
  assert.deepEqual(nativeRequest, directMessagesRequest(recording), "independent direct native request differs from Messages acquisition");
  const capture = checkDirectMessagesExchanges(recording.config, actual);
  assert.deepEqual(capture, recording.observedSDK, "independent direct replay differs from the observed live SDK result");
  return { reference: { client: "anthropic-node", version }, inputs: recording.inputs, capture, nativeRequest };
}

async function generateCases(cases: TestCase[], filename: string, options: { check?: boolean; scenario?: string },
  generate: (tc: TestCase, signal: AbortSignal) => Promise<unknown>) {
  const selected = cases.filter(tc => options.scenario === undefined || tc.name === options.scenario);
  assert.ok(selected.length, "no recorded SDK cases matched");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  for (const tc of selected) {
    const file = join(tc.dir, filename);
    const expectation = await generate(tc, controller.signal);
    const generated = JSON.stringify(expectation, null, 2) + "\n";
    if (options.check) assert.equal(readFileSync(file, "utf8"), generated, `stale direct SDK expectation: ${tc.name}`);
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
    console.log(`${options.check ? "verified" : "generated"}: ${tc.name}`);
  }
}

export async function generateChatCases(root: string, options: { check?: boolean; scenario?: string }) {
  const { verifyChatReferenceVersion } = await import("./gateway-chat-client.mts");
  const { chatExpectedFile, discoverChatCases, loadChatCase } = await import("./gateway-inbound-scenarios.mts");
  const version = officialClientPin("openai");
  verifyChatReferenceVersion(version);
  await generateCases(discoverChatCases(root), chatExpectedFile, options,
    (tc, signal) => generateChatExpectation(loadChatCase(tc, version), version, signal));
}

export async function generateMessagesCases(root: string, options: { check?: boolean; scenario?: string }) {
  const { verifyMessagesReferenceVersion } = await import("./gateway-messages-client.mts");
  const { messagesExpectedFile, discoverMessagesCases, loadMessagesCase } = await import("./gateway-messages-fixtures.mts");
  const version = officialClientPin("@anthropic-ai/sdk");
  verifyMessagesReferenceVersion(version);
  await generateCases(discoverMessagesCases(root), messagesExpectedFile, options,
    (tc, signal) => generateMessagesExpectation(loadMessagesCase(tc, version), version, signal));
}
