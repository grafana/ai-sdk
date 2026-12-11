import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chatExpectedFile, checkBackendBearer, checkChatCapture, discoverChatCases, loadChatCase, type ChatExpectation } from "./gateway-inbound-scenarios.mts";
import { captureChat, verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { replayRequestErrors, startReplayServer } from "./replay.mts";

const tools = import.meta.dirname;

export async function generateChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string, signal: AbortSignal): Promise<ChatExpectation> {
  const token = `direct-${randomUUID()}`;
  const replay = await startReplayServer(recording.tc.provider, undefined, req => checkBackendBearer(req.headers, token));
  try {
    const session = replay.activate(recording.tc.name, recording.fixture);
    const capture = await captureChat({ baseURL: `${replay.url}/v1/`, token, request: recording.request }, signal);
    await replay.close();
    assert.deepEqual([...replayRequestErrors(session), ...replay.stray], []);
    assert.equal(session.requests.length, 1, "expected one direct Chat request");
    const { method, path, headers, body } = session.requests[0];
    const nativeRequest = { method, path, headers, body };
    assert.deepEqual(nativeRequest, recording.nativeRequest, "official SDK request differs from the explicit reference request projection");
    checkChatCapture(capture);
    assert.deepEqual(capture, recording.observedSDK, "independent direct replay differs from the observed live SDK result");
    return { reference: { client: "openai-node", version }, inputs: recording.inputs, capture, nativeRequest };
  } catch (error) {
    throw new Error(String(error).replaceAll(token, "<redacted>"));
  } finally {
    await replay.close();
  }
}

export async function generateChatCases(root: string, options: { check?: boolean; scenario?: string }) {
  const version = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies.openai;
  verifyChatReferenceVersion(version);
  const cases = discoverChatCases(root).filter(tc => options.scenario === undefined || tc.name === options.scenario);
  assert.ok(cases.length, "no recorded Chat cases matched");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  for (const tc of cases) {
    const file = join(tc.dir, chatExpectedFile);
    const recording = loadChatCase(tc, version);
    const expectation = await generateChatExpectation(recording, version, controller.signal);
    const generated = JSON.stringify(expectation, null, 2) + "\n";
    if (options.check) assert.equal(readFileSync(file, "utf8"), generated, `stale direct SDK expectation: ${tc.name}`);
    else {
      const directory = mkdtempSync(join(tc.dir, ".inbound-generate-"));
      try {
        const pending = join(directory, chatExpectedFile);
        writeFileSync(pending, generated);
        renameSync(pending, file);
      } finally {
        rmSync(directory, { force: true, recursive: true });
      }
    }
    console.log(`${options.check ? "verified" : "generated"}: ${tc.name}`);
  }
}
