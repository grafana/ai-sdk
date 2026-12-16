import { isDeepStrictEqual } from "node:util";
import { parse } from "yaml";
import { z } from "zod";
import { hash, revision, sha256 } from "./gateway-compatibility-ci.mts";

const scenarios = ["imported-quota", "late-failure", "native-failure-omitted", "incomplete-length", "incomplete-content-filter",
  "transport-truncated", "caller-canceled", "route-deadline"] as const;
const driver = z.enum(["openai-go", "openai-node"]);
const side = z.enum(["direct", "mounted"]);
const importedFixture = z.strictObject({ fixture: z.literal("openai-error.1"), input: z.literal("input.chunks.txt"),
  sha256, commit: revision, version: z.string().regex(/^\d+\.\d+\.\d+$/) });
const exchange = z.strictObject({ side, stage: z.literal("complete"), invoked: z.literal(true), nativeRequests: z.literal(1),
  status: z.union([z.literal(200), z.literal(429)]), sdk: z.enum(["stream-error", "http-error", "transport-error", "resolved", "eof", "aborted"]),
  wireEnd: z.enum(["eof", "interrupted", "unread"]), wireTerminals: z.array(z.enum(["response.failed", "response.incomplete"])).max(1),
  errorCode: z.enum(["insufficient_quota", "rate_limit_exceeded", "upstream_error", "unavailable"]).optional(),
  incompleteReason: z.enum(["max_output_tokens", "content_filter"]).optional(), backendDisconnected: z.literal(true).optional(), passed: z.literal(true) });
const row = z.strictObject({ id: z.string().regex(/^responses-terminal\/[a-z-]+\/(openai-go|openai-node)$/),
  scenario: z.enum(scenarios), source: z.enum(["upstream", "synthetic"]), driver, sdkVersion: z.string().regex(/^v?\d+\.\d+\.\d+$/),
  exchanges: z.array(exchange), passed: z.literal(true) });
export const terminalSummary = z.strictObject({ status: z.literal("passed"), groupErrorCount: z.literal(0),
  publicPath: z.string().regex(/^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/v1\/responses$/),
  input: importedFixture, rows: z.array(row) });
export const terminalReport = z.strictObject({ evidenceKind: z.literal("ci-verified-terminal-summary"), routeScope: z.literal("namespace"),
  importedFixture, rows: z.array(row) });

type Exchange = z.infer<typeof exchange>;
type Row = z.infer<typeof row>;

function expectedExchange(scenario: Row["scenario"], client: Row["driver"], leg: Exchange["side"]) {
  const go = client === "openai-go";
  const sdk = go ? "eof" : "resolved";
  switch (scenario) {
    case "imported-quota":
      return leg === "mounted" ? { status: 429, sdk: ["http-error"], ends: ["eof"], terminal: undefined, error: "rate_limit_exceeded" }
        : { status: 200, sdk: ["stream-error"], ends: go ? ["eof", "unread"] : ["eof", "interrupted"], terminal: "response.failed", error: "insufficient_quota" };
    case "transport-truncated":
      if (leg === "direct") return { status: 200, sdk: ["transport-error"], ends: ["interrupted"], terminal: undefined };
      return { status: 200, sdk: [sdk], ends: ["eof"], terminal: "response.failed", error: "upstream_error" };
    case "native-failure-omitted":
    case "late-failure":
      return { status: 200, sdk: [sdk], ends: ["eof"], terminal: "response.failed", error: scenario === "late-failure" ? "unavailable" : "upstream_error" };
    case "incomplete-length":
    case "incomplete-content-filter":
      return { status: 200, sdk: [sdk], ends: ["eof"], terminal: "response.incomplete",
        reason: scenario === "incomplete-length" ? "max_output_tokens" : "content_filter" };
    case "caller-canceled":
      return { status: 200, sdk: ["aborted"], ends: ["interrupted"], terminal: undefined, disconnected: true };
    case "route-deadline":
      return { status: 200, sdk: [sdk, "transport-error"], ends: ["eof", "interrupted"], terminal: undefined, disconnected: true };
  }
}

export function verifyResponsesTerminals(value: z.infer<typeof terminalSummary>, blob: (path: string) => Buffer,
  pins: Record<Row["driver"], string>) {
  const root = "test/conformance";
  const config = (path: string): unknown => parse(blob(`${root}/${path}`).toString("utf8"));
  const index = z.object({ "openai-error.1": z.literal("error") }).parse(config("openai/upstream/INDEX.yaml"));
  const baseline = z.object({ upstream: z.object({ commit: revision }), packages: z.object({ "@ai-sdk/openai": z.string() }) }).parse(config("upstream.yaml"));
  const path = `openai/upstream/${index["openai-error.1"]}/${value.input.input}`;
  if (value.input.sha256 !== hash(blob(`${root}/${path}`)) || value.input.commit !== baseline.upstream.commit ||
      value.input.version !== baseline.packages["@ai-sdk/openai"]) throw new Error("terminal import does not match the reviewed fixture");

  const byID = new Map(value.rows.map(actual => [actual.id, actual]));
  const rows = scenarios.flatMap(scenario => driver.options.map(client => {
    const id = `responses-terminal/${scenario}/${client}`;
    const actual = byID.get(id);
    const legs = scenario === "imported-quota" || scenario === "transport-truncated" ? ["direct", "mounted"] : ["mounted"];
    if (!actual || actual.scenario !== scenario || actual.driver !== client || actual.sdkVersion !== pins[client] ||
        actual.source !== (scenario === "imported-quota" ? "upstream" : "synthetic") || !isDeepStrictEqual(actual.exchanges.map(leg => leg.side), legs)) {
      throw new Error("terminal inventory, SDK or leg mismatch");
    }
    for (const observed of actual.exchanges) {
      const expected = expectedExchange(scenario, client, observed.side);
      const terminals = observed.wireEnd === "unread" || !expected.terminal ? [] : [expected.terminal];
      if (observed.status !== expected.status || !expected.sdk.includes(observed.sdk) || !expected.ends.includes(observed.wireEnd) ||
          !isDeepStrictEqual(observed.wireTerminals, terminals) || observed.errorCode !== expected.error ||
          observed.incompleteReason !== expected.reason || observed.backendDisconnected !== expected.disconnected) {
        throw new Error("terminal HTTP, SDK, wire or disconnect mismatch");
      }
    }
    return actual;
  }));
  if (rows.length !== value.rows.length || byID.size !== rows.length) throw new Error("unexpected terminal inventory");
  return terminalReport.parse({ evidenceKind: "ci-verified-terminal-summary", routeScope: "namespace", importedFixture: value.input, rows });
}
