import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { verifyInboundReport } from "./gateway-inbound-verification.mts";

const checkout = "a".repeat(40);
const ids = readFileSync(new URL("./gateway-chat-required-ids.txt", import.meta.url), "utf8").trim().split("\n");

function successfulReport() {
  const filter: Record<string, string> = { lane: "inbound" };
  const errors: string[] = [];
  return {
    scope: "full-lane", filter, candidate: { revision: checkout, checkoutStatus: "" },
    expectedRows: [...ids],
    rows: ids.map(id => ({ id, lane: "inbound", inboundAPI: "openai-chat-completions",
      outcome: "passed", invoked: true, failedStage: null, errors: [] })),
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
    assert.equal(verifyInboundReport(output, checkout), ids.length);
    assert.throws(() => verifyInboundReport(output, "b".repeat(40)), /tested checkout SHA/);

    const combined = successfulReport();
    const messagesID = "inbound/messages-unary-text/anthropic-messages/anthropic-go";
    combined.expectedRows.push(messagesID);
    combined.rows.push({ ...combined.rows[0], id: messagesID, inboundAPI: "anthropic-messages" });
    writeFileSync(report, JSON.stringify(combined));
    assert.throws(() => verifyInboundReport(output, checkout), new RegExp(`unexpected result: ${messagesID}`));
    const expandedRegistry = [...ids, messagesID];
    assert.equal(verifyInboundReport(output, checkout, expandedRegistry), ids.length + 1);
    combined.rows.pop();
    combined.expectedRows.pop();
    writeFileSync(report, JSON.stringify(combined));
    assert.throws(() => verifyInboundReport(output, checkout, expandedRegistry), new RegExp(`missing result: ${messagesID}`));

    for (const [change, failure] of [
      [(r) => { r.scope = "filtered"; }, /expected full-lane/],
      [(r) => { r.filter.row = ids[0]; }, /expected unfiltered inbound/],
      [(r) => { r.candidate.checkoutStatus = " M fixture"; }, /clean checkout/],
      [(r) => { r.errors.push("inbound setup failed"); }, /harness errors/],
      [(r) => { r.rows.pop(); }, /missing result/],
      [(r) => { r.rows.pop(); r.expectedRows.pop(); }, /missing result/],
      [(r) => { r.rows.push(r.rows[0]); }, /duplicate result/],
      [(r) => { r.rows[0].outcome = "failed"; }, /row did not pass/],
      [(r) => { r.rows[0].invoked = false; }, /passed without client invocation/],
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
