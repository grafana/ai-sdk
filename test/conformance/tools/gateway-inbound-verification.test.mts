import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { verifyInboundReport } from "./gateway-inbound-verification.mts";

const checkout = "a".repeat(40);
const chatIDs = readFileSync(new URL("./gateway-chat-required-ids.txt", import.meta.url), "utf8").trim().split("\n");
const messagesIDs = readFileSync(new URL("./gateway-messages-required-ids.txt", import.meta.url), "utf8").trim().split("\n");

function successfulReport() {
  const filter: Record<string, string> = { lane: "inbound" };
  const errors: string[] = [];
  return {
    scope: "full-lane", filter, candidate: { revision: checkout, checkoutStatus: "" },
    expectedRows: [...chatIDs, ...messagesIDs],
    rows: [
      ...chatIDs.map(id => ({ id, inboundAPI: "openai-chat-completions" })),
      ...messagesIDs.map(id => ({ id, inboundAPI: "anthropic-messages" })),
    ].map(row => ({ ...row, lane: "inbound", outcome: "passed", invoked: true, failedStage: null, errors: [] })),
    errors,
  };
}

test("the inbound gate only accepts one complete report from the current checkout", () => {
  const output = mkdtempSync(join(tmpdir(), "inbound-verifier-"));
  try {
    assert.throws(() => verifyInboundReport(output, checkout), /one fresh conformance report/);
    const directory = join(output, "conformance-report");
    mkdirSync(directory);
    assert.throws(() => verifyInboundReport(output, checkout), /ENOENT/);
    const report = join(directory, "report.json");
    writeFileSync(report, "not JSON");
    assert.throws(() => verifyInboundReport(output, checkout), SyntaxError);
    writeFileSync(report, JSON.stringify(successfulReport()));
    assert.equal(verifyInboundReport(output, checkout), chatIDs.length + messagesIDs.length);
    assert.throws(() => verifyInboundReport(output, "b".repeat(40)), /tested checkout SHA/);

    for (const id of [chatIDs[0], messagesIDs[0]]) {
      const missing = successfulReport();
      missing.expectedRows = missing.expectedRows.filter(expected => expected !== id);
      missing.rows = missing.rows.filter(row => row.id !== id);
      writeFileSync(report, JSON.stringify(missing));
      assert.throws(() => verifyInboundReport(output, checkout), new RegExp(`missing result: ${id}`));
    }

    for (const [change, failure] of [
      [(r) => { r.scope = "filtered"; }, /expected full-lane/],
      [(r) => { r.filter.row = chatIDs[0]; }, /expected unfiltered inbound/],
      [(r) => { r.candidate.checkoutStatus = " M fixture"; }, /clean checkout/],
      [(r) => { r.errors.push("inbound setup failed"); }, /harness errors/],
      [(r) => { r.rows.pop(); }, /missing result/],
      [(r) => { r.rows.pop(); r.expectedRows.pop(); }, /missing result/],
      [(r) => { r.rows.push(r.rows[0]); }, /duplicate result/],
      [(r) => { r.rows[0].outcome = "failed"; }, /row did not pass/],
      [(r) => { r.rows[0].invoked = false; }, /never invoked/],
    ] satisfies Array<[(report: ReturnType<typeof successfulReport>) => void, RegExp]>) {
      const input = successfulReport();
      change(input);
      writeFileSync(report, JSON.stringify(input));
      assert.throws(() => verifyInboundReport(output, checkout), failure);
    }

    mkdirSync(join(output, "conformance-extra"));
    assert.throws(() => verifyInboundReport(output, checkout), /one fresh conformance report/);
  } finally {
    rmSync(output, { recursive: true, force: true });
  }
});
