import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { checkResults, type Result } from "./gateway-conformance-report.mts";
import { reconcileIDs } from "./gateway-matrix.mts";
import { checkChatInventory, registeredInboundIDs } from "./gateway-inbound.mts";

interface InboundReport {
  scope: string;
  filter: unknown;
  candidate: { revision: string; checkoutStatus: string };
  expectedRows: string[];
  rows: Result[];
  errors: string[];
}

export function verifyInboundReport(output: string, checkout: string, registeredIDs: readonly string[] = registeredInboundIDs()): number {
  assert.match(checkout, /^[0-9a-f]{40}$/, "expected the full checkout SHA");
  const [directory, ...extra] = readdirSync(output, { withFileTypes: true });
  assert.ok(directory?.isDirectory() && directory.name.startsWith("conformance-") && !extra.length,
    "expected exactly one fresh conformance report directory");
  const report = JSON.parse(readFileSync(join(output, directory.name, "report.json"), "utf8")) as InboundReport;
  assert.equal(report.scope, "full-lane", "expected full-lane conformance");
  assert.deepEqual(report.filter, { lane: "inbound" }, "expected unfiltered inbound conformance");
  assert.equal(report.candidate?.revision, checkout, "report must match the tested checkout SHA");
  assert.equal(report.candidate.checkoutStatus, "", "report requires a clean checkout");
  assert.ok(Array.isArray(report.errors) && !report.errors.length, "report contains harness errors or lacks error accounting");
  assert.ok(Array.isArray(report.expectedRows) && report.expectedRows.length &&
    report.expectedRows.every(id => typeof id === "string" && id.startsWith("inbound/")), "missing or invalid expected inbound IDs");
  assert.ok(Array.isArray(report.rows) && report.rows.every(row => row?.lane === "inbound" &&
    typeof row.id === "string" && row.id.startsWith("inbound/")), "missing or invalid inbound results");
  const registered = registeredIDs.map(id => ({ id }));
  const errors = [
    ...checkChatInventory(report.rows),
    ...reconcileIDs(registered, report.expectedRows.map(id => ({ id }))),
    ...checkResults(registered, report.rows),
  ];
  assert.ok(!errors.length, errors.join("; "));
  for (const row of report.rows) {
    assert.ok(row.outcome === "passed" && row.invoked === true && row.failedStage === null &&
      Array.isArray(row.errors) && !row.errors.length, `row did not pass: ${row.id}`);
  }
  return report.rows.length;
}

if (import.meta.main) {
  try {
    const [, , output, checkout] = process.argv;
    assert.ok(output && checkout && process.argv.length === 4, "usage: gateway-inbound-verification.mts <output> <checkout-sha>");
    const count = verifyInboundReport(output, checkout);
    console.log(`Verified ${count}/${count} full inbound rows for checkout ${checkout}`);
  } catch (error) {
    console.error(`Inbound report verification: ${error instanceof Error ? error.message : error}`);
    process.exitCode = 1;
  }
}
