import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { parseArgs } from "node:util";
import { chatExpectedFile, checkBackendBearer, checkChatCapture, discoverChatCases, loadChatCase, verifyChatReferenceVersion, type ChatExpectation, type DriverInput } from "./gateway-inbound-scenarios.mts";
import { command } from "./gateway-runtime.mts";
import { replayRequestErrors, startReplayServer } from "./replay.mts";

const tools = import.meta.dirname;

export async function generateChatExpectation(recording: ReturnType<typeof loadChatCase>, version: string, signal: AbortSignal): Promise<ChatExpectation> {
  const token = `direct-${randomUUID()}`;
  const replay = await startReplayServer(recording.tc.provider, undefined, req => checkBackendBearer(req.headers, token));
  try {
    const session = replay.activate(recording.tc.name, recording.fixture);
    const input: DriverInput = { baseURL: `${replay.url}/v1/`, token, request: recording.referenceRequest };
    const capture: unknown = JSON.parse(await command(process.execPath, ["--import", "tsx", join(tools, "gateway-chat-node.mts")], {
      cwd: tools, input, signal, timeout: 20_000,
    }));
    await replay.close();
    assert.deepEqual([...replayRequestErrors(session), ...replay.stray], []);
    assert.equal(session.requests.length, 1, "expected one direct Chat request");
    const { method, path, headers, body } = session.requests[0];
    const nativeRequest = { method, path, headers, body };
    assert.deepEqual(nativeRequest, recording.recorded, "official SDK request differs from the explicit recorded Chat request contract");
    checkChatCapture(capture);
    return { reference: { client: "openai-node", version }, inputs: recording.inputs, capture, nativeRequest };
  } catch (error) {
    throw new Error(String(error).replaceAll(token, "<redacted>"));
  } finally {
    await replay.close();
  }
}

async function main() {
  const { values } = parseArgs({ options: { check: { type: "boolean" }, scenario: { type: "string" } } });
  const version = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies.openai;
  verifyChatReferenceVersion(version);
  const cases = discoverChatCases(dirname(tools)).filter(tc => values.scenario === undefined || tc.name === values.scenario);
  assert.ok(cases.length, "no recorded Chat cases matched");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort(new Error(signal)));
  for (const tc of cases) {
    const file = join(tc.dir, chatExpectedFile);
    const generated = JSON.stringify(await generateChatExpectation(loadChatCase(tc), version, controller.signal), null, 2) + "\n";
    if (values.check) assert.equal(readFileSync(file, "utf8"), generated, `stale direct SDK expectation: ${tc.name}`);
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
    console.log(`${values.check ? "verified" : "generated"}: ${tc.name}`);
  }
}

if (import.meta.main) main().catch(error => { console.error(error); process.exitCode = 1; });
