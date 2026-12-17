import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { checkBackendBearer, discoverChatCases, loadChatCase, loadChatExpectation } from "./gateway-inbound-scenarios.mts";
import { buildInboundGoDriver, captureInboundDriver, checkInboundRequests } from "./gateway-inbound.mts";
import { runChatExchanges, type ChatCapture } from "./gateway-chat-client.mts";
import type { Result } from "./gateway-conformance-report.mts";
import { command } from "./gateway-runtime.mts";
import { startReplayServer } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const gateway = resolve(root, "../../ai-gateway");
const version = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies.openai;

test("the Chat and Messages Go driver excludes the Responses SDK from its dependency graph", async (t) => {
  const responsesPackages = async (flags: string[]) => {
    const deps = await command("go", ["list", "-mod=readonly", ...flags, "-deps", "./test/conformance-driver"], { cwd: gateway, signal: t.signal });
    return deps.split("\n").filter(pkg => /^github\.com\/openai\/openai-go\/v4(?:\/|$)/.test(pkg));
  };
  assert.deepEqual(await responsesPackages(["-tags=conformance_legacy"]), []);
  assert.ok((await responsesPackages([])).includes("github.com/openai/openai-go/v4/responses"));
});

test("the official Go driver matches the fresh Chat acquisition through direct replay", async (t) => {
  const directory = mkdtempSync(join(tmpdir(), "recorded-chat-go-"));
  const driver = join(directory, "sdk-driver");
  const token = "direct-backend-key";
  try {
    await buildInboundGoDriver(gateway, driver, t.signal);
    const signal = AbortSignal.any([t.signal, AbortSignal.timeout(90_000)]);
    for (const tc of discoverChatCases(join(root, "testdata/inbound"))) {
      const fixture = loadChatCase(tc, version);
      const expected = loadChatExpectation(fixture, version);
      const replay = await startReplayServer(tc.provider, undefined, req => checkBackendBearer(req.headers, token));
      try {
        const session = replay.activate(tc.name, fixture.fixture);
        const result: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
        const actual = await runChatExchanges(fixture.config, fixture.request, async request => {
          return await captureInboundDriver(result, driver, [], {
            input: { baseURL: `${replay.url}/v1/`, token, request }, signal,
          }) as ChatCapture;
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
