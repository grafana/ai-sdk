import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { executeWireRow } from "./gateway.mts";
import { runMatrix, type Row, type Stage } from "./gateway-matrix.mts";
import type { ReplayServer, ReplaySession } from "./replay.mts";

const row = { id: "anthropic/recorded/fixture/go", name: "anthropic/recorded/fixture", dir: ".", provider: "anthropic", client: "go" } satisfies Row;

test("ProviderWire keeps malformed output evidence without inventing capture or a client invocation", async t => {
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
    process.stdout.write(input.operation === 'execute' ? ${JSON.stringify(output)} : JSON.stringify([
      'request count mismatch: expected 2, got ' + input.requests.length,
    ]));
  `, { mode: 0o700 });

  for (const scenario of ["malformed", "missing", "canceled", "provider-rejection"] as const) {
    await t.test(scenario, async () => {
      rmSync(operations, { force: true });
      const controller = new AbortController();
      const visited: string[] = [];
      const replayErrors: string[] = [];
      const session: ReplaySession = {
        requestCount: 0, requests: [],
        get errors() {
          return existsSync(operations) && readFileSync(operations, "utf8").includes("compare") ? [...replayErrors, "late replay error"] : replayErrors;
        },
      };
      const replay: ReplayServer = {
        url: "http://127.0.0.1", stray: [],
        activate: () => { visited.push("activate"); return session; },
        deactivate: () => {
          visited.push("deactivate");
          if (scenario === "malformed") throw new Error("deactivate failed");
          if (scenario === "missing") replayErrors.push("replay consumed 0 of 2 inputs");
        },
        close: async () => {},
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
            return { replay, fixture: { responses: [], unary: false }, baseURL: replay.url, token, modelID: "fixture" };
          }, [sharedSecret]);
        },
      });
      assert.ok(evidence);
      assert.equal("capture" in evidence, false);
      assert.equal(result.invoked, scenario === "malformed");
      const attempted = existsSync(operations) ? readFileSync(operations, "utf8") : "";
      if (scenario === "malformed") {
        assert.equal(attempted, "execute\ncompare\n");
        assert.deepEqual(visited, ["activate", "deactivate"]);
        assert.equal(result.outcome, "failed");
        assert.equal(result.stage, "harness");
        assert.deepEqual(result.errors, ["Error: invalid client capture", "deactivating replay: Error: deactivate failed", "request count mismatch: expected 2, got 0", "late replay error"]);
        assert.match(evidence.driverOutput ?? "", /^invalid JSON <redacted>/);
        assert.equal(evidence.driverOutput?.length, 64 * 1024);
        assert.doesNotMatch(JSON.stringify({ evidence, result }), /temp|tail/);
      } else if (scenario === "provider-rejection") {
        assert.equal(attempted, "compare\n");
        assert.deepEqual(visited, []);
        assert.equal(result.outcome, "failed");
        assert.equal(result.stage, "provider-setup");
        assert.deepEqual(result.errors, ["Error: provider configuration rejected", "request count mismatch: expected 2, got 0"]);
        assert.equal("driverOutput" in evidence, false);
      } else {
        assert.equal(attempted, "");
        assert.deepEqual(visited, scenario === "missing" ? ["activate", "deactivate"] : []);
        assert.equal(result.outcome, "not-executed");
        assert.equal(result.stage, scenario === "missing" ? "execution" : "harness");
        assert.match(result.errors[0], scenario === "missing" ? /ENOENT/ : /canceled before SDK spawn/);
        assert.deepEqual(result.errors.slice(1), scenario === "missing" ? ["replay consumed 0 of 2 inputs"] : []);
        assert.equal("driverOutput" in evidence, false);
      }
    });
  }
});
