import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { checkBackendBearer, discoverChatCases, loadChatCase, loadChatExpectation } from "./gateway-inbound-scenarios.mts";
import { captureInboundDriver, checkInboundRequests } from "./gateway-inbound.mts";
import { runChatExchanges, type ChatCapture } from "./gateway-chat-client.mts";
import type { Result } from "./gateway-conformance-report.mts";
import { command } from "./gateway-runtime.mts";
import { startReplayServer } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const version = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies.openai;

test("the official Go driver matches the fresh Chat acquisition through direct replay", async () => {
  const directory = mkdtempSync(join(tmpdir(), "recorded-chat-go-"));
  const signal = AbortSignal.timeout(90_000);
  const driver = join(directory, "sdk-driver");
  const token = "direct-backend-key";
  try {
    await command("go", ["build", "-mod=readonly", "-o", driver, "./test/conformance-driver"], {
      cwd: resolve(root, "../../ai-gateway"), signal, timeout: 80_000,
    });
    for (const tc of discoverChatCases(join(root, "testdata/inbound"))) {
      const fixture = loadChatCase(tc, version);
      const expected = loadChatExpectation(fixture, version);
      const replay = await startReplayServer(tc.provider, undefined, req => checkBackendBearer(req.headers, token));
      try {
        const session = replay.activate(tc.name, fixture.fixture);
        const result: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
        const actual = await runChatExchanges(fixture.config, fixture.request, async request => {
          const { sdk, ...projection } = await captureInboundDriver(result, driver, [], {
            input: { baseURL: `${replay.url}/v1/`, token, request }, signal,
          }) as ChatCapture;
          assert.ok(sdk?.result, "direct Go driver did not capture the full SDK result");
          return projection;
        });
        await replay.close();
        assert.equal(result.invoked, true, tc.name);
        assert.deepEqual(replay.stray, [], tc.name);
        checkInboundRequests(expected.nativeRequest, session);
        assert.deepEqual(actual, expected.capture, tc.name);
      } finally {
        await replay.close();
      }
    }
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
});
