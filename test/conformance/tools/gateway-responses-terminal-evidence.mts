import { isDeepStrictEqual } from "node:util";
import { type loadQuota, nativeFaults, terminalRows, type TerminalRow } from "./gateway-responses-terminal-cases.mts";
import type { ResponsesDriver } from "./gateway-responses-termination.mts";

type ExpectedRow = typeof terminalRows[number];
type Side = ExpectedRow["sides"][number];
const stages = ["invocation", "sdk-wire", "native", "complete"] as const;

function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function list(value: unknown): unknown[] { return Array.isArray(value) ? value : []; }
function empty(value: unknown) { return Array.isArray(value) && value.length === 0; }

function expectedExchange({ scenario, driver }: ExpectedRow, side: Side) {
  const go = driver === "openai-go";
  const eventTerminal = go ? "eof" : "resolved";
  switch (scenario) {
    case "imported-quota": return side === "direct"
      ? { status: 200, sdk: ["stream-error"], wireEnd: go ? ["eof", "unread"] : ["eof", "interrupted"], wireTerminals: go ? [[], ["response.failed"]] : [["response.failed"]], errorCode: "insufficient_quota" }
      : { status: 429, sdk: ["http-error"], wireEnd: ["eof"], wireTerminals: [[]], errorCode: "rate_limit_exceeded" };
    case "transport-truncated": return side === "direct"
      ? { status: 200, sdk: ["transport-error"], wireEnd: ["interrupted"], wireTerminals: [[]] }
      : { status: 200, sdk: [eventTerminal], wireEnd: ["eof"], wireTerminals: [["response.failed"]], errorCode: "upstream_error" };
    case "native-failure-omitted": return { status: 200, sdk: [eventTerminal], wireEnd: ["eof"], wireTerminals: [["response.failed"]], errorCode: "upstream_error" };
    case "late-failure": return { status: 200, sdk: [eventTerminal], wireEnd: ["eof"], wireTerminals: [["response.failed"]], errorCode: "unavailable" };
    case "incomplete-length":
    case "incomplete-content-filter": return { status: 200, sdk: [eventTerminal], wireEnd: ["eof"], wireTerminals: [["response.incomplete"]],
      incompleteReason: scenario === "incomplete-length" ? "max_output_tokens" : "content_filter" };
    case "caller-canceled": return { status: 200, sdk: ["aborted"], wireEnd: ["interrupted"], wireTerminals: [[]], backendDisconnected: true };
    case "route-deadline": return { status: 200, sdk: [eventTerminal, "transport-error"], wireEnd: ["eof", "interrupted"], wireTerminals: [[]], backendDisconnected: true };
  }
}

export function inspectRequiredTerminalEvidence(raw: unknown, expected: {
  pins: Record<ResponsesDriver, string>;
  input?: ReturnType<typeof loadQuota>["provenance"];
  rows?: readonly TerminalRow[];
}) {
  const selected = expected.rows ?? terminalRows;
  const report = object(raw);
  const actualRows = list(report.rows).map(object);
  const groupErrorCount = Array.isArray(report.errors) ? report.errors.length : null;
  const selectedIDs = new Set(selected.map(row => row.id));
  let valid = report.started === true && groupErrorCount === 0 && selected.length > 0 && selectedIDs.size === selected.length
    && actualRows.length === selected.length && !!expected.input && isDeepStrictEqual(report.input, expected.input)
    && typeof report.publicPath === "string" && /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/v1\/responses$/.test(report.publicPath);
  const rows = selected.map(row => {
    const { id, scenario, source, driver, sides } = row;
    const matches = actualRows.filter(actual => actual.id === id);
    const actual = matches[0] ?? {};
    const exchanges = list(actual.exchanges).map(object);
    const legs = sides.map(side => {
      const matches = exchanges.filter(exchange => exchange.side === side);
      const exchange = matches[0] ?? {};
      const stage = stages.find(stage => stage === exchange.stage);
      const nativeFault = nativeFaults.find(fault => fault === exchange.nativeFault);
      const { status, sdk, wireEnd, wireTerminals, backendDisconnected, errorCode, incompleteReason } = expectedExchange(row, side);
      const terminals = wireTerminals.find(types => isDeepStrictEqual(exchange.wireTerminals, types));
      const quotaPrefix = scenario === "imported-quota" && side === "direct" && driver === "openai-go" && terminals?.length === 0;
      const passed = matches.length === 1 && stage === "complete" && exchange.invoked === true && exchange.nativeRequests === 1
        && exchange.status === status && typeof exchange.sdk === "string" && sdk.includes(exchange.sdk)
        && typeof exchange.wireEnd === "string" && wireEnd.includes(exchange.wireEnd)
        && terminals !== undefined && (!quotaPrefix || exchange.wireEnd === "unread") && exchange.backendDisconnected === backendDisconnected
        && exchange.errorCode === errorCode && exchange.incompleteReason === incompleteReason && exchange.nativeFault === undefined;
      return { side, stage: stage ?? "not-started", nativeFault, ...(passed && { invoked: true, nativeRequests: 1, status, sdk: exchange.sdk,
        wireEnd: exchange.wireEnd, wireTerminals: terminals, errorCode, incompleteReason, backendDisconnected }), passed };
    });
    const passed = matches.length === 1 && actual.scenario === scenario && actual.source === source && actual.driver === driver
      && actual.sdkVersion === expected.pins[driver] && exchanges.length === sides.length && empty(actual.errors) && legs.every(leg => leg.passed);
    valid &&= passed;
    return { id, scenario, driver, source, sdkVersion: expected.pins[driver], exchanges: legs, passed };
  });
  return { status: !raw || report.started === false ? "not-started" as const : valid ? "passed" as const : "failed" as const, groupErrorCount, rows,
    ...(valid && { publicPath: report.publicPath, input: expected.input }) };
}
