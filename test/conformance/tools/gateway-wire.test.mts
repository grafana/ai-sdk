import assert from "node:assert/strict";
import { cpSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { performance } from "node:perf_hooks";
import { test } from "node:test";
import { loadConfig } from "./common.mts";
import { executeWireRow, prepareWireRoutes } from "./gateway.mts";
import { runMatrix, type Row, type Stage } from "./gateway-matrix.mts";
import type { ReplaySession } from "./replay.mts";

const row = { id: "anthropic/recorded/fixture/go", name: "anthropic/recorded/fixture", dir: ".", provider: "anthropic", client: "go" } satisfies Row;

test("ProviderWire admission isolates unsupported unary replay and malformed routes from valid siblings", async t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-wire-admission-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const unary = join(import.meta.dirname, "../anthropic/upstream/unary-text-generation");
  const malformed = join(directory, "malformed");
  cpSync(unary, malformed, { recursive: true });
  writeFileSync(join(malformed, "config.yaml"), JSON.stringify({
    ...loadConfig(unary), providerOptions: { anthropic: { fallbacks: [null] } },
  }));
  const unsupported = { ...row, id: "unsupported-unary", dir: unary, provider: "unknown" };
  const invalid = { ...row, id: "bad-route", dir: malformed };
  const valid = { ...row, id: "valid-sibling", dir: unary };
  const { routes, unrouted } = await prepareWireRoutes([unsupported, invalid, valid], new AbortController().signal, async providers => {
    assert.deepEqual(providers, ["anthropic"]);
    return { ports: { anthropic: 43210 } };
  });
  assert.deepEqual([...routes.keys()], [valid]);
  assert.equal(routes.get(valid)?.route.replayURL, "http://replay:43210");
  assert.deepEqual([...unrouted.keys()], [unsupported, invalid]);
  assert.match(unrouted.get(unsupported) ?? "", /missing replay\/configuration adapter/);
  assert.match(unrouted.get(invalid) ?? "", /null/);
});

test("ProviderWire routes each selected index to its own provider lane", async () => {
  const dir = join(import.meta.dirname, "../openai/recorded/simple-text");
  const rows = Array.from({ length: 3 }, (_, index) => ({ ...row, provider: "openai", dir, id: `openai/${index}/go` }));
  const { routes, unrouted } = await prepareWireRoutes(rows, new AbortController().signal, async providers => {
    assert.deepEqual(providers, ["openai"]);
    return { ports: { openai: 41300, "openai-1": 41301 } };
  }, [0, 1, 0]);
  assert.equal(unrouted.size, 0);
  assert.deepEqual([...routes.values()].map(({ route }) => route.instance), ["openai", "openai-1", "openai"]);
  const [first, second, third] = [...routes.values()].map(({ route }) => route);
  assert.notEqual(first.modelID, second.modelID);
  assert.equal(first.modelID, third.modelID);
  assert.equal(second.replayURL, "https://api.openai.com:4401/v1");
});

test("ProviderWire distinguishes absent native evidence, malformed SDK output, and uninvoked clients", async t => {
  const directory = mkdtempSync(join(tmpdir(), "gateway-wire-evidence-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const binary = join(directory, "driver");
  const operations = join(directory, "operations.txt");
  const token = "temporary-client-token";
  const sharedSecret = "temporary-shared-secret";
  const prefix = `invalid JSON ${token}\n`;
  const output = prefix + "a".repeat(64 * 1024 - prefix.length - 4) + sharedSecret + "a".repeat(64) + "tail";
  writeFileSync(binary, `#!/usr/bin/env node
    const fs = require('node:fs');
    const input = JSON.parse(fs.readFileSync(0, 'utf8'));
    fs.appendFileSync(${JSON.stringify(operations)}, input.operation + '\\n');
    process.stdout.write(input.operation === 'execute'
      ? input.modelID === 'valid' ? JSON.stringify({chunks: [], usage: []}) : ${JSON.stringify(output)}
      : JSON.stringify(input.requests.length === 1 ? [] : ['request count mismatch: expected 2, got ' + input.requests.length]));
  `, { mode: 0o700 });

  const phases = {
    completed: { replayActivateMs: 11, sdkChildMs: 1, replayDeactivateMs: 21, comparisonMs: 1 },
    malformed: { replayActivateMs: 11, sdkChildMs: 1, replayDeactivateMs: 21 },
    "snapshot-lost": { replayActivateMs: 11, sdkChildMs: 1, replayDeactivateMs: 21 },
    missing: { replayActivateMs: 11, replayDeactivateMs: 21 },
    canceled: {},
    "canceled-after-activation": { replayActivateMs: 11, replayDeactivateMs: 21 },
    "provider-rejection": { comparisonMs: 1 },
    "replay-activation-failed": { replayActivateMs: 11 },
  } as const;
  for (const scenario of Object.keys(phases) as (keyof typeof phases)[]) {
    await t.test(scenario, async t => {
      rmSync(operations, { force: true });
      let now = 0;
      t.mock.method(performance, "now", () => now++);
      const controller = new AbortController();
      const visited: string[] = [];
      const activate = async () => {
        visited.push("activate");
        now += 10;
        if (scenario === "replay-activation-failed") throw new Error("replay control closed");
        if (scenario === "canceled-after-activation") controller.abort(new Error("canceled after replay activation"));
      };
      const deactivate = async (): Promise<ReplaySession> => {
        visited.push("deactivate");
        now += 20;
        if (scenario === "malformed" || scenario === "snapshot-lost") throw new Error("deactivate failed");
        if (scenario === "completed") {
          const native = { method: "POST", path: "/fixture", headers: {}, body: {}, bodyJSON: "{}" };
          return { requestCount: 1, requests: [native], errors: [] };
        }
        return { requestCount: 0, requests: [], errors: ["replay consumed 0 of 2 inputs"] };
      };
      let evidence: Awaited<ReturnType<typeof executeWireRow>> | undefined;
      const { rows: [result] } = await runMatrix<Row, Stage>([row], {
        signal: controller.signal, stage: "harness",
        attempt: async (row, execution) => {
          if (scenario === "canceled") controller.abort(new Error("canceled before SDK spawn"));
          evidence = await executeWireRow(row, execution, scenario === "missing" ? join(directory, "missing") : binary, controller.signal, () => {
            if (scenario === "provider-rejection") {
              execution.outcome = "failed";
              execution.stage = "provider-setup";
              throw new Error("provider configuration rejected");
            }
            return { activate, deactivate, baseURL: "http://127.0.0.1", token, modelID: scenario === "snapshot-lost" || scenario === "completed" ? "valid" : "fixture" };
          }, [sharedSecret]);
        },
      });
      assert.ok(evidence);
      assert.deepEqual(evidence.timings, phases[scenario]);
      assert.equal("capture" in evidence, scenario === "snapshot-lost" || scenario === "completed");
      assert.equal(result.invoked, scenario === "malformed" || scenario === "snapshot-lost" || scenario === "completed");
      const attempted = existsSync(operations) ? readFileSync(operations, "utf8") : "";
      if (scenario === "completed") {
        assert.equal(attempted, "execute\ncompare\n");
        assert.deepEqual(visited, ["activate", "deactivate"]);
        assert.equal(result.outcome, "passed");
        assert.deepEqual(result.errors, []);
      } else if (scenario === "malformed") {
        assert.equal(attempted, "execute\n");
        assert.deepEqual(visited, ["activate", "deactivate"]);
        assert.equal(result.outcome, "failed");
        assert.equal(result.stage, "harness");
        assert.deepEqual(result.errors, ["Error: invalid client capture", "deactivating replay: Error: deactivate failed"]);
        assert.match(evidence.driverOutput ?? "", /^invalid JSON <redacted>/);
        assert.equal(evidence.driverOutput?.length, 64 * 1024);
        assert.doesNotMatch(JSON.stringify({ evidence, result }), /temp|tail/);
      } else if (scenario === "snapshot-lost") {
        assert.equal(attempted, "execute\n");
        assert.equal(result.outcome, "failed");
        assert.equal(result.stage, "harness");
        assert.deepEqual(result.errors, ["deactivating replay: Error: deactivate failed"]);
        assert.deepEqual(evidence.capture, { chunks: [], usage: [] });
        assert.ok("nativeEvidence" in evidence);
        assert.equal(evidence.nativeEvidence, "unavailable");
        assert.equal(evidence.comparisonSkipped, "native evidence unavailable");
        assert.equal("requestCount" in evidence, false);
        assert.equal("requests" in evidence, false);
      } else if (scenario === "provider-rejection") {
        assert.equal(attempted, "compare\n");
        assert.deepEqual(visited, []);
        assert.equal(result.outcome, "failed");
        assert.equal(result.stage, "provider-setup");
        assert.deepEqual(result.errors, ["Error: provider configuration rejected", "request count mismatch: expected 2, got 0"]);
        assert.equal("driverOutput" in evidence, false);
      } else if (scenario === "replay-activation-failed") {
        assert.equal(attempted, "");
        assert.deepEqual(visited, ["activate"]);
        assert.equal(result.outcome, "not-executed");
        assert.equal(result.stage, "harness");
        assert.deepEqual(result.errors, ["Error: replay control closed"]);
      } else {
        const activated = scenario !== "canceled";
        assert.equal(attempted, "");
        assert.deepEqual(visited, activated ? ["activate", "deactivate"] : []);
        assert.equal(result.outcome, "not-executed");
        assert.equal(result.stage, activated ? "execution" : "harness");
        assert.match(result.errors[0], scenario === "missing" ? /ENOENT/ : /canceled (?:before SDK spawn|after replay activation)/);
        assert.deepEqual(result.errors.slice(1), activated ? ["replay consumed 0 of 2 inputs"] : []);
        assert.equal("driverOutput" in evidence, false);
      }
    });
  }
});
