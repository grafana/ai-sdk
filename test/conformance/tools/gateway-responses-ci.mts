import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";
import type { ResponseStreamEvent } from "openai/resources/responses/responses";
import { parseRequestSnapshots } from "./common.mts";
import { pinnedModule, runGatewayConformance } from "./gateway-conformance.mts";
import { observeResponses, recordedResponsesOutcome } from "./gateway-responses-inbound.mts";
import { replayInputFiles } from "./replay.mts";

const tools = import.meta.dirname;
const fixtureRoot = resolve(tools, "../openai/recorded");
const backend = "openai-responses";
export const requiredFilter = { lane: "inbound", nativeBackend: backend } as const;
const goModule = "github.com/openai/openai-go/v4";
const refusals = [
  { method: "POST", authenticated: false, status: 401 },
  { method: "GET", authenticated: true, status: 405, allow: "POST" },
  { method: "POST", authenticated: true, status: 400, parameter: "store" },
] as const;

class InvalidEvidence extends Error {}

function check(condition: unknown, label: string): asserts condition {
  if (!condition) throw new InvalidEvidence(label);
}

function object(value: unknown, label: string): Record<string, unknown> {
  check(value && typeof value === "object" && !Array.isArray(value), label);
  return value as Record<string, unknown>;
}

function list(value: unknown, label: string): unknown[] {
  check(Array.isArray(value), label);
  return value;
}

function readJSON(path: string): unknown {
  try { return JSON.parse(readFileSync(path, "utf8")); }
  catch { throw new InvalidEvidence("missing or unreadable JSON evidence"); }
}

function empty(value: unknown) {
  return Array.isArray(value) && value.length === 0;
}

function buildValues(info: unknown[], name: string) {
  return info.filter(line => typeof line === "string" && line.startsWith(`\tbuild\t${name}=`));
}

export function readInventory(value: unknown = readJSON(join(tools, "gateway-responses-ci-inventory.json"))) {
  const rows = list(value, "invalid expected inventory").map(entry => {
    const { id, turns } = object(entry, "invalid expected row");
    const match = typeof id === "string" && /^inbound\/([a-z0-9-]+)\/openai-responses\/(openai-go|openai-node)$/.exec(id);
    check(match && typeof id === "string" && typeof turns === "number" && Number.isSafeInteger(turns) && turns > 0, "invalid expected row identity or turns");
    return { id, turns, scenario: match[1], client: match[2] === "openai-go" ? "openai-go" as const : "openai-node" as const };
  });
  check(rows.length > 0 && new Set(rows.map(row => row.id)).size === rows.length, "empty or duplicate expected inventory");
  return rows;
}

type Inventory = ReturnType<typeof readInventory>;

function fixtureWitness(row: Inventory[number]) {
  const dir = join(fixtureRoot, row.scenario);
  const names = replayInputFiles(dir);
  check(names.length === row.turns && names.every(name => name.endsWith(".chunks.txt")), `${row.id}: unexpected recorded inputs`);
  const tapes = names.map(name => readFileSync(join(dir, name)));
  const inputs = names.map((name, i) => ({ name, sha256: createHash("sha256").update(tapes[i]).digest("hex") }));
  const outcomes = tapes.map(tape => {
    const frame: ResponseStreamEvent = JSON.parse(tape.toString("utf8").trimEnd().split("\n").at(-1)!);
    check(frame.type === "response.completed", `${row.id}: recorded stream did not complete`);
    return recordedResponsesOutcome(frame.response);
  });
  const snapshots = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
  check(snapshots.length === row.turns && snapshots.every(req => req.method === "POST" && req.path === "/v1/responses"), `${row.id}: unexpected recorded requests`);
  return { inputs, snapshots, outcomes };
}

export function verifyResponsesEvidence({ report: rawReport, readRow, expected, revision }: {
  report: unknown; readRow: (name: string) => unknown; expected: Inventory; revision: string;
}) {
  const report = object(rawReport, "invalid replay report");
  const candidate = object(report.candidate, "missing checkout evidence");
  check(candidate.revision === revision && candidate.checkoutStatus === "", "replay was not built from the clean candidate revision");
  check(report.scope === "filtered" && isDeepStrictEqual(report.filter, requiredFilter) && isDeepStrictEqual(report.profiles, [backend]), "unexpected Responses replay scope");
  const expectedIDs = new Set(expected.map(row => row.id));
  const selected = list(report.expectedRows, "missing replay selection");
  check(expectedIDs.size > 0 && selected.length === expected.length && isDeepStrictEqual(new Set(selected), expectedIDs), "replay selection differs from required identity set");
  check(empty(report.errors), "replay did not complete cleanly");

  const pins = {
    "openai-go": pinnedModule(readFileSync(resolve(tools, "../../../ai-gateway/go.mod"), "utf8"), goModule),
    "openai-node": object(object(readJSON(join(tools, "package.json")), "missing SDK pins").dependencies, "missing SDK pins").openai,
  };
  const build = object(object(report.laneEvidence, "missing lane evidence").inbound, "missing build evidence");
  const plugin = list(build.pluginBuildInfo, "missing plugin build info");
  const host = list(build.hostBuildInfo, "missing host build info");
  const driver = list(build.goDriverBuildInfo, "missing Go SDK driver build info");
  const packagePaths = ["pkg", "test/platformhost/cmd/plugin-host", "test/conformance-driver"];
  check([plugin, host, driver].every((info, i) => isDeepStrictEqual(info.filter(line => typeof line === "string" && line.startsWith("\tpath\t")),
    [`\tpath\tgithub.com/grafana/ai-sdk/ai-gateway/${packagePaths[i]}`])), "missing or contradictory binary package evidence");
  check([plugin, host].every(info => isDeepStrictEqual(buildValues(info, "-race"), ["\tbuild\t-race=true"])) &&
    isDeepStrictEqual(buildValues(plugin, "-tags"), ["\tbuild\t-tags=gatewaytest"]), "missing or contradictory race/TLS build evidence");
  check([plugin, host, driver].every(info => isDeepStrictEqual(buildValues(info, "vcs.revision"), [`\tbuild\tvcs.revision=${revision}`]) &&
    isDeepStrictEqual(buildValues(info, "vcs.modified"), ["\tbuild\tvcs.modified=false"])), "binaries do not identify the clean candidate revision");
  const entries = driver.flatMap((line, index) => typeof line === "string" && line.startsWith(`\tdep\t${goModule}\t`) ? [index] : []);
  const [index] = entries;
  check(entries.length === 1 && String(driver[index]).startsWith(`\tdep\t${goModule}\t${pins["openai-go"]}\th1:`) &&
    !String(driver[index + 1]).startsWith("\t=>\t"), "missing or contradictory pinned Go SDK build evidence");
  const rawResults = list(report.rows, "missing row results");
  const results = new Map(rawResults.map(value => {
    const result = object(value, "invalid row result");
    return [result.id, result];
  }));
  check(rawResults.length === expected.length && results.size === expected.length, "missing or duplicate row results");
  const seenArtifacts = new Set<string>();
  const rows = expected.map(row => {
    const { id, scenario, client, turns } = row;
    const clientVersion = pins[client];
    const result = results.get(id);
    check(result && result.lane === "inbound" && result.scenario === scenario && result.inboundAPI === backend && result.nativeBackend === backend &&
      result.source === "recorded" && result.host === "platform-test-host" && result.client === client && typeof clientVersion === "string" && result.clientVersion === clientVersion,
    `${id}: missing or incorrect row identity`);
    check(result.outcome === "passed" && result.invoked === true && result.failedStage === null && empty(result.errors), `${id}: no successful SDK execution`);
    const name = result.artifact;
    check(typeof name === "string" && /^inbound-\d+\.json$/.test(name) && !seenArtifacts.has(name), `${id}: missing or reused row artifact`);
    seenArtifacts.add(name);
    const evidence = object(readRow(name), `${id}: invalid row artifact`);
    check(isDeepStrictEqual(evidence.result, result), `${id}: row artifact does not match report`);
    const { inputs, snapshots, outcomes } = fixtureWitness(row);
    check(isDeepStrictEqual(evidence.inputs, inputs), `${id}: recorded inputs do not match`);
    check(evidence.publicTransport === "https" && typeof evidence.publicPath === "string" &&
      /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/v1\/responses$/.test(evidence.publicPath), `${id}: missing authenticated namespace HTTPS route evidence`);
    check(evidence.refusalNativeRequestCount === 0 && isDeepStrictEqual(evidence.refusals, refusals), `${id}: missing native-zero refusal evidence`);

    function leg(name: "direct" | "mounted") {
      const label = `${id}: ${name}`;
      const side = object(evidence[name], `${label} evidence missing`);
      const native = object(side.native, `${label} native evidence missing`);
      const captures = list(side.captures, `${label} captures missing`).map(value => object(value, `${label} capture invalid`));
      const requests = list(native.requests, `${label} requests missing`);
      check(side.transport === "https" && side.credentialMatched === true && side.sdkInvocations === turns && captures.length === turns &&
        native.requestCount === turns && empty(native.errors) && requests.length === turns, `${label} invocation, HTTPS, credential or request counts do not match`);
      const sdk = captures.map(value => {
        const capture = value as unknown as Parameters<typeof observeResponses>[0];
        try { return observeResponses(capture, client); }
        catch { throw new InvalidEvidence(`${label} invalid SDK stream evidence`); }
      });
      const observations = sdk.map((observation, turn) => {
        if (name === "mounted") {
          const final = object(captures[turn].final, `${label} terminal response missing`);
          check(final.model === "public/conformance", `${label} missing public model`);
        }
        const expectedRequest = snapshots[turn];
        const request = object(requests[turn], `${label} request missing`);
        const body = object(request.body, `${label} request body missing`);
        check(request.method === expectedRequest.method && request.path === expectedRequest.path &&
          isDeepStrictEqual(body, { ...object(expectedRequest.body, `${label} fixture request body missing`), store: false }), `${label} native request differs from recording`);
        const previous = captures[turn - 1];
        const outputs = (turn > 0 ? list(body.input, `${label} missing tool continuation input`) : []).filter(item =>
          object(item, `${label} invalid tool continuation input`).type === "function_call_output");
        if (turn > 0) {
          const previousItems = list(object(previous.final, `${label} previous terminal missing`).output, `${label} previous output missing`);
          const callIDs = previousItems.map(item => object(item, `${label} previous output item invalid`))
            .filter(item => item.type === "function_call").map(item => item.call_id);
          check(callIDs.length > 0 && callIDs.every(callID => typeof callID === "string" && callID.length > 0 && outputs.some(item =>
            object(item, `${label} tool output invalid`).call_id === callID)), `${label} tool result does not correlate with preceding SDK calls`);
        }
        return { events: observation.events.length, interim: observation.interim.length, terminalStatus: "completed", toolContinuation: turn > 0 };
      });
      return { sdk, proof: { transport: "https", sdkInvocations: turns, nativeRequests: turns, credentialMatched: true, observations } };
    }
    const direct = leg("direct");
    const mounted = leg("mounted");
    check(isDeepStrictEqual(direct.sdk, mounted.sdk), `${id}: mounted SDK stream differs from direct SDK stream`);
    for (const [turn, { events, interim, ...outcome }] of direct.sdk.entries()) {
      check(isDeepStrictEqual(outcome, outcomes[turn]), `${id}: SDK terminal evidence differs from the recorded input`);
    }
    return { id, client, clientVersion, outcome: "passed", invoked: true, fixtureSource: "vercel-adapter-native-jsonl", inputs, publicTransport: "https",
      direct: direct.proof, mounted: mounted.proof, refusals, refusalNativeRequestCount: 0 };
  });
  const { pluginHostBuildMs, goDriverBuildMs } = build;
  check(typeof pluginHostBuildMs === "number" && Number.isFinite(pluginHostBuildMs) && pluginHostBuildMs >= 0 &&
    typeof goDriverBuildMs === "number" && Number.isFinite(goDriverBuildMs) && goDriverBuildMs >= 0, "missing build timings");
  return { build: { revision, host: "platform-test-host", pluginRace: true, hostRace: true, pluginTestTrust: "gatewaytest",
    pluginHostBuildMs: Math.round(pluginHostBuildMs), goDriverBuildMs: Math.round(goDriverBuildMs) }, rows };
}

function candidateSource(env: NodeJS.ProcessEnv) {
  const { GITHUB_SHA: revision, GITHUB_RUN_ID: runID, GITHUB_RUN_ATTEMPT: attempt, GITHUB_EVENT_NAME: event } = env;
  check(revision && /^[a-f0-9]{40}$/.test(revision) && runID && /^[1-9]\d*$/.test(runID) && attempt && /^[1-9]\d*$/.test(attempt) &&
    (event === "pull_request" || event === "push" || event === "merge_group"), "invalid CI run attribution");
  return { revision, runID, attempt, event };
}

async function main(output: string, signal: AbortSignal) {
  const candidate = candidateSource(process.env);
  const expected = readInventory();
  const scratch = mkdtempSync(join(tmpdir(), "gateway-responses-ci-"));
  let evidence: ReturnType<typeof verifyResponsesEvidence> | undefined;
  let diagnostic: string | undefined;
  try {
    const result = await runGatewayConformance(["--lane", requiredFilter.lane, "--backend", requiredFilter.nativeBackend, "--output", scratch], signal);
    check(!signal.aborted, "Responses replay canceled");
    check(result.passed, "Responses replay failed; see row status above");
    evidence = verifyResponsesEvidence({ report: readJSON(join(result.output, "report.json")),
      readRow: name => readJSON(join(result.output, name)), expected, revision: candidate.revision });
  } catch (error) {
    diagnostic = error instanceof InvalidEvidence ? error.message : "Responses replay or evidence collection failed";
  } finally {
    try { rmSync(scratch, { recursive: true, force: true }); }
    catch { diagnostic = "Responses scratch cleanup failed"; }
  }
  if (signal.aborted) diagnostic ??= "Responses replay canceled";
  writeFileSync(output, JSON.stringify({ version: 1, candidate, filter: requiredFilter, profiles: [backend],
    expectedRows: expected.map(row => row.id), status: diagnostic ? "failed" : "passed", diagnostic, ...(!diagnostic && evidence) }, null, 2) + "\n", { flag: "wx" });
  if (diagnostic) throw new InvalidEvidence(diagnostic);
  console.log(`Verified ${expected.length} recorded Responses rows for ${candidate.revision}.`);
}

if (import.meta.main) {
  assert.ok(process.argv.length === 3, "expected a new output file");
  const controller = new AbortController();
  const abort = () => controller.abort();
  const interrupts = ["SIGINT", "SIGTERM"] as const;
  for (const interrupt of interrupts) process.on(interrupt, abort);
  const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(12 * 60_000)]);
  main(process.argv[2], signal).catch(error => {
    console.error(error instanceof InvalidEvidence ? error.message : "could not create or publish required Responses evidence");
    process.exitCode = 1;
  }).finally(() => {
    for (const interrupt of interrupts) process.off(interrupt, abort);
  });
}
