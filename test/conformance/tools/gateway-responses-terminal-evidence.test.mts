import assert from "node:assert/strict";
import { dirname } from "node:path";
import { test } from "node:test";
import { runGatewayConformance } from "./gateway-conformance.mts";
import { loadQuota, runResponsesTerminals, terminalRows } from "./gateway-responses-terminal-cases.mts";
import { inspectRequiredTerminalEvidence } from "./gateway-responses-terminal-evidence.mts";

const input = loadQuota(dirname(import.meta.dirname)).provenance;
const pins = { "openai-go": "v4.test", "openai-node": "7.test" };

function observation() {
  return {
    started: true, input, publicPath: "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-1/v1/responses", errors: [],
    rows: terminalRows.map(({ sides, ...row }) => ({
      ...row, sdkVersion: pins[row.driver], errors: [], exchanges: sides.map(side => {
        const exchange = { side, invoked: true, stage: "complete", status: 200, nativeRequests: 1,
          sdk: row.driver === "openai-go" ? "eof" : "resolved", wireEnd: "eof", wireTerminals: [] as string[],
          errorCode: undefined as string | undefined, incompleteReason: undefined as string | undefined, backendDisconnected: undefined as boolean | undefined };
        if (row.scenario === "imported-quota") {
          if (side === "direct") return { ...exchange, sdk: "stream-error", errorCode: "insufficient_quota",
            ...(row.driver === "openai-go" ? { wireEnd: "unread" } : { wireTerminals: ["response.failed"] }) };
          return { ...exchange, status: 429, sdk: "http-error", errorCode: "rate_limit_exceeded" };
        }
        if (row.scenario === "transport-truncated" && side === "direct") return { ...exchange, sdk: "transport-error", wireEnd: "interrupted" };
        if (row.scenario === "transport-truncated" || row.scenario === "late-failure" || row.scenario === "native-failure-omitted") {
          return { ...exchange, wireTerminals: ["response.failed"], errorCode: row.scenario === "late-failure" ? "unavailable" : "upstream_error" };
        }
        if (row.scenario === "caller-canceled") return { ...exchange, sdk: "aborted", wireEnd: "interrupted", backendDisconnected: true };
        if (row.scenario === "route-deadline") return { ...exchange, backendDisconnected: true };
        return { ...exchange, wireTerminals: ["response.incomplete"], incompleteReason: row.scenario === "incomplete-length" ? "max_output_tokens" : "content_filter" };
      }),
    })),
  };
}

test("required terminal evidence rejects missing, mixed or false-passing witnesses", async t => {
  const expected = { pins, input };
  const good = inspectRequiredTerminalEvidence(observation(), expected);
  assert.equal(good.status, "passed");
  assert.equal(good.rows.length, 16);
  assert.equal(good.rows.flatMap(row => row.exchanges).length, 20);
  assert.ok(good.rows.every(row => row.passed && row.exchanges.every(leg => leg.passed)));
  assert.equal(inspectRequiredTerminalEvidence(undefined, expected).status, "not-started");
  assert.equal(inspectRequiredTerminalEvidence({ ...observation(), started: false }, expected).status, "not-started");
  const controls: [string, (report: ReturnType<typeof observation>) => void][] = [
    ["missing row", report => { report.rows.pop(); }],
    ["duplicated row", report => { report.rows[1] = report.rows[0]; }],
    ["wrong source", report => { report.rows[0].source = "synthetic"; }],
    ["wrong fixture", report => { report.input = { ...input, sha256: "changed" }; }],
    ["catalog route substituted for namespace", report => { report.publicPath = report.publicPath.replace("/v1/responses", "/modelcatalogs/example/v1/responses"); }],
    ["no SDK invocation", report => { report.rows[0].exchanges[0].invoked = false; }],
    ["multiple native attempts", report => { report.rows[0].exchanges[0].nativeRequests = 2; }],
    ["native fault without explicit row errors", report => { Object.assign(report.rows[0].exchanges[0], { nativeFault: "credential-role" }); }],
    ["Go quota prefix incorrectly ended cleanly", report => { report.rows[0].exchanges[0].wireEnd = "eof"; }],
    ["wire failed terminal after mounted startup 429", report => { report.rows[0].exchanges[1].wireTerminals = ["response.failed"]; }],
    ["native explicit failure reduced to generic transport failure", report => { report.rows.find(row => row.scenario === "late-failure")!.exchanges[0].errorCode = "upstream_error"; }],
    ["length misclassified as content filter", report => { report.rows.find(row => row.scenario === "incomplete-length")!.exchanges[0].incompleteReason = "content_filter"; }],
    ["cancellation did not disconnect before cleanup", report => { report.rows.find(row => row.scenario === "caller-canceled")!.exchanges[0].backendDisconnected = false; }],
    ["deadline mislabeled completed", report => { report.rows.find(row => row.scenario === "route-deadline")!.exchanges[0].wireTerminals = ["response.completed"]; }],
  ];
  for (const [name, mutate] of controls) await t.test(name, () => {
    const report = observation();
    mutate(report);
    assert.equal(inspectRequiredTerminalEvidence(report, expected).status, "failed");
  });
  const report = observation();
  const failure = inspectRequiredTerminalEvidence({ ...report, rows: report.rows.slice(0, 1), errors: ["sensitive raw diagnostic from canceled run"] }, expected);
  assert.equal(failure.status, "failed");
  assert.equal(failure.groupErrorCount, 1);
  assert.equal(failure.rows[0].passed, true);
  assert.equal(failure.rows[1].exchanges[0].stage, "not-started");
  assert.ok(!JSON.stringify(failure).includes("sensitive raw diagnostic"));
});

test("a terminal shard validates just its planned rows without ignoring extra or duplicate rows", () => {
  const rows = terminalRows.filter(row => row.scenario === "imported-quota");
  const expected = { pins, input, rows };
  const full = observation();
  const partial = { ...full, rows: full.rows.filter(row => row.scenario === "imported-quota") };
  const proof = inspectRequiredTerminalEvidence(partial, expected);
  assert.equal(proof.status, "passed");
  assert.deepEqual(proof.rows.map(row => row.id), rows.map(row => row.id));
  assert.equal(inspectRequiredTerminalEvidence(full, expected).status, "failed");
  assert.equal(inspectRequiredTerminalEvidence(partial, { ...expected, rows: [rows[0], rows[0]] }).status, "failed");
  partial.rows[0].exchanges[0].invoked = false;
  assert.equal(inspectRequiredTerminalEvidence(partial, expected).status, "failed");
});

test("a terminal-only Node slice fails before host setup when its SDK pin differs", async () => {
  const invalidPath = "/not-a-terminal-build";
  await assert.rejects(runResponsesTerminals({
    binaries: invalidPath, gateway: invalidPath, tools: invalidPath, driverFile: invalidPath,
    signal: AbortSignal.timeout(2_000), tls: { certificate: "", keyFile: "" }, pins, protect() {},
  }, terminalRows.filter(row => row.driver === "openai-node").slice(0, 1)), /installed official OpenAI client must match the manifest pin/);
});

test("required terminal mode cannot be applied to a partial or non-Responses invocation", async () => {
  for (const args of [[], ["--lane", "inbound", "--backend", "openai-responses", "--client", "openai-node"]]) {
    await assert.rejects(runGatewayConformance(args, AbortSignal.timeout(2_000), { requiredResponsesTerminals: true }), /needs the full inbound Responses selection/);
  }
});
