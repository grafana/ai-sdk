import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";
import type { ResponseStreamEvent } from "openai/resources/responses/responses";
import { parseRequestSnapshots } from "./common.mts";
import { pinnedModule, runGatewayConformance } from "./gateway-conformance.mts";
import { redactResponsesEvidence, responsesNativeRequests } from "./gateway-responses-inbound.mts";
import { observeResponses, recordedResponsesOutcome, recordedResponsesTrace, type ResponsesCapture, type ResponsesLeg } from "./gateway-responses-observation.mts";
import { replayInputFiles } from "./replay.mts";
import { loadQuota, terminalRows, type TerminalRow } from "./gateway-responses-terminal-cases.mts";
import { phaseDuration, positiveMilliseconds } from "./gateway-shard-timings.mts";
import { inspectRequiredTerminalEvidence } from "./gateway-responses-terminal-evidence.mts";
import { officialClientPin } from "./official-profile.mts";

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

function recordedInputs(row: Inventory[number]) {
  const dir = join(fixtureRoot, row.scenario);
  const names = replayInputFiles(dir);
  check(names.length === row.turns && names.every(name => name.endsWith(".chunks.txt")), `${row.id}: unexpected recorded inputs`);
  const tapes = names.map(name => readFileSync(join(dir, name)));
  const inputs = names.map((name, i) => ({ name, sha256: createHash("sha256").update(tapes[i]).digest("hex") }));
  return { dir, tapes, inputs };
}

function fixtureWitness(row: Inventory[number]) {
  const { dir, tapes, inputs } = recordedInputs(row);
  const outcomes = tapes.map(tape => {
    const events: ResponseStreamEvent[] = tape.toString("utf8").trimEnd().split("\n").map(line => JSON.parse(line));
    const frame = events.at(-1);
    check(frame?.type === "response.completed", `${row.id}: recorded stream did not complete`);
    return { ...recordedResponsesOutcome(frame.response, "direct"), trace: recordedResponsesTrace(events) };
  });
  const snapshots = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
  check(snapshots.length === row.turns && snapshots.every(req => req.method === "POST" && req.path === "/v1/responses"), `${row.id}: unexpected recorded requests`);
  const bodies = snapshots.map(snapshot => ({ ...object(snapshot.body, `${row.id}: fixture request body missing`), store: false }));
  return { inputs, snapshots, outcomes, nativeBodies: responsesNativeRequests(bodies, tapes) };
}

export function verifyResponsesEvidence({ report: rawReport, readRow, expected, revision, shard = false }: {
  report: unknown; readRow: (name: string) => unknown; expected: Inventory; revision: string; shard?: boolean;
}) {
  const report = object(rawReport, "invalid replay report");
  const candidate = object(report.candidate, "missing checkout evidence");
  check(candidate.revision === revision && candidate.checkoutStatus === "", "replay was not built from the clean candidate revision");
  check(report.scope === (shard ? "shard" : "filtered") && isDeepStrictEqual(report.filter, requiredFilter) && isDeepStrictEqual(report.profiles, [backend]), "unexpected Responses replay scope");
  const expectedIDs = new Set(expected.map(row => row.id));
  const selected = list(report.expectedRows, "missing replay selection");
  check((shard || expectedIDs.size > 0) && selected.length === expected.length && isDeepStrictEqual(new Set(selected), expectedIDs), "replay selection differs from required identity set");
  check(empty(report.errors), "replay did not complete cleanly");

  const pins = requiredSDKPins();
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
    const { inputs, snapshots, outcomes, nativeBodies } = fixtureWitness(row);
    check(isDeepStrictEqual(evidence.inputs, inputs), `${id}: recorded inputs do not match`);
    check(evidence.publicTransport === "https" && typeof evidence.publicPath === "string" &&
      /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/v1\/responses$/.test(evidence.publicPath), `${id}: missing authenticated namespace HTTPS route evidence`);
    check(evidence.refusalNativeRequestCount === 0 && isDeepStrictEqual(evidence.refusals, refusals), `${id}: missing native-zero refusal evidence`);

    function leg(name: ResponsesLeg) {
      const label = `${id}: ${name}`;
      const side = object(evidence[name], `${label} evidence missing`);
      const native = object(side.native, `${label} native evidence missing`);
      const captures = list(side.captures, `${label} captures missing`).map(value => object(value, `${label} capture invalid`) as unknown as ResponsesCapture);
      const requests = list(native.requests, `${label} requests missing`);
      check(side.transport === "https" && side.credentialMatched === true && side.sdkInvocations === turns && captures.length === turns &&
        native.requestCount === turns && empty(native.errors) && requests.length === turns, `${label} invocation, HTTPS, credential or request counts do not match`);
      const requestChecks = list(side.sdkRequestChecks, `${label} SDK request checks missing`);
      check(requestChecks.length === turns && requestChecks.every(result => result === true), `${label} SDK sent-request checks do not match`);
      const sdk = captures.map(capture => {
        try { return observeResponses(capture, client, name); }
        catch { throw new InvalidEvidence(`${label} invalid SDK stream evidence`); }
      });
      const observations = sdk.map((observation, turn) => {
        if (name === "mounted") {
          check(captures[turn].final.model === "public/conformance", `${label} missing public model`);
        }
        const expectedRequest = snapshots[turn];
        const request = object(requests[turn], `${label} request missing`);
        const body = object(request.body, `${label} request body missing`);
        check(request.method === expectedRequest.method && request.path === expectedRequest.path &&
          isDeepStrictEqual(body, redactResponsesEvidence(nativeBodies[name][turn])), `${label} native request differs from recording`);
        if (turn > 0) {
          const before = list(nativeBodies[name][turn - 1].input, `${label} missing previous input`);
          const outputs = list(body.input, `${label} missing tool continuation input`).slice(before.length)
            .map(item => object(item, `${label} invalid tool continuation input`))
            .filter(item => item.type === "function_call_output");
          const calls = captures[turn - 1].calls;
          check(calls.length > 0 && isDeepStrictEqual(outputs.map(item => item.call_id), calls.map(call => call.call_id)),
            `${label} tool result does not correlate with preceding SDK calls`);
        }
        return { events: captures[turn].events.length, interim: captures[turn].interim.length,
          functionCalls: observation.outcomes.filter(item => item.type === "function_call").length, sdkRequestMatched: true,
          terminalStatus: "completed", toolContinuation: turn > 0 };
      });
      return { sdk, proof: { transport: "https", sdkInvocations: turns, nativeRequests: turns, credentialMatched: true, observations } };
    }
    const direct = leg("direct");
    const mounted = leg("mounted");
    check(isDeepStrictEqual(direct.sdk, mounted.sdk), `${id}: mounted SDK stream differs from direct SDK stream`);
    for (const [turn, outcome] of direct.sdk.entries()) {
      check(isDeepStrictEqual(outcome, outcomes[turn]), `${id}: SDK stream evidence differs from the recorded input`);
    }
    return { id, client, clientVersion, outcome: "passed" as const, invoked: true, fixtureSource: "vercel-adapter-native-jsonl", inputs, publicTransport: "https",
      direct: direct.proof, mounted: mounted.proof, refusals, refusalNativeRequestCount: 0 };
  });
  const { pluginHostBuildMs, goDriverBuildMs } = build;
  check(typeof pluginHostBuildMs === "number" && Number.isFinite(pluginHostBuildMs) && pluginHostBuildMs >= 0 &&
    typeof goDriverBuildMs === "number" && Number.isFinite(goDriverBuildMs) && goDriverBuildMs >= 0, "missing build timings");
  return { build: { revision, host: "platform-test-host", pluginRace: true, hostRace: true, pluginTestTrust: "gatewaytest",
    pluginHostBuildMs: Math.round(pluginHostBuildMs), goDriverBuildMs: Math.round(goDriverBuildMs) }, rows };
}

export function candidateSource(env: NodeJS.ProcessEnv) {
  const { GITHUB_SHA: revision, GITHUB_RUN_ID: runID, GITHUB_RUN_ATTEMPT: attempt, GITHUB_EVENT_NAME: event } = env;
  check(revision && /^[a-f0-9]{40}$/.test(revision) && runID && /^[1-9]\d*$/.test(runID) && attempt && /^[1-9]\d*$/.test(attempt) &&
    (event === "pull_request" || event === "push" || event === "merge_group"), "invalid CI run attribution");
  return { revision, runID, attempt, event };
}

export type Candidate = Omit<ReturnType<typeof candidateSource>, "event"> & { event: ReturnType<typeof candidateSource>["event"] | "local" };

function requiredSDKPins() {
  return {
    "openai-go": pinnedModule(readFileSync(resolve(tools, "../../../ai-gateway/go.mod"), "utf8"), goModule),
    "openai-node": officialClientPin("openai"),
  };
}

export function verifyPublishedResponsesEvidence(raw: unknown, candidate: Candidate, replayIDs: Set<string>, terminalIDs: Set<string>) {
  const proof = object(raw, "missing or invalid required Responses evidence");
  check(proof.version === 1 && proof.status === "passed" && isDeepStrictEqual(proof.candidate, candidate), "invalid required Responses run attribution or verdict");
  check(isDeepStrictEqual(proof.filter, requiredFilter) && isDeepStrictEqual(proof.profiles, [backend]), "unexpected published Responses replay scope");
  const pins = requiredSDKPins();
  const build = object(proof.build, "missing verified Responses build evidence");
  check(build.revision === candidate.revision && build.host === "platform-test-host" && build.pluginRace === true && build.hostRace === true &&
    build.pluginTestTrust === "gatewaytest", "incorrect verified Responses build evidence");
  const expected = readInventory().filter(row => replayIDs.has(row.id));
  const selected = list(proof.expectedRows, "missing published Responses selection");
  check(expected.length === replayIDs.size && selected.length === replayIDs.size && isDeepStrictEqual(new Set(selected), replayIDs), "unexpected published Responses selection");
  const results = list(proof.rows, "missing published Responses rows").map(row => object(row, "invalid published Responses row"));
  check(results.length === expected.length, "wrong number of published Responses rows");
  for (const row of expected) {
    const matches = results.filter(result => result.id === row.id);
    const result = matches[0];
    check(matches.length === 1 && result.outcome === "passed" && result.invoked === true && result.client === row.client &&
      result.clientVersion === pins[row.client] && result.publicTransport === "https" && result.refusalNativeRequestCount === 0 &&
      isDeepStrictEqual(result.refusals, refusals), `${row.id}: missing or incorrect published SDK execution`);
    const { inputs, outcomes } = fixtureWitness(row);
    check(isDeepStrictEqual(result.inputs, inputs), `${row.id}: published input digests do not match`);
    const observations = outcomes.map(({ trace, outcomes }, i) => ({
      events: trace.length + 3, interim: trace.filter(event => event.delta !== undefined).length,
      functionCalls: outcomes.filter(item => item.type === "function_call").length,
      sdkRequestMatched: true, terminalStatus: "completed", toolContinuation: i > 0,
    }));
    for (const leg of ["direct", "mounted"]) {
      const side = object(result[leg], `${row.id}: missing published ${leg} leg`);
      check(side.transport === "https" && side.sdkInvocations === row.turns && side.nativeRequests === row.turns && side.credentialMatched === true &&
        isDeepStrictEqual(side.observations, observations), `${row.id}: incorrect published ${leg} leg`);
    }
  }
  const terminals = object(proof.terminals, "missing published terminal evidence");
  const rows = list(terminals.rows, "missing published terminal rows");
  if (!terminalIDs.size) {
    check(terminals.status === "not-started" && rows.length === 0, "unexpected terminal evidence");
    return;
  }
  const expectedTerminals = terminalRows.filter(row => terminalIDs.has(row.id));
  check(expectedTerminals.length === terminalIDs.size && terminals.status === "passed" && terminals.groupErrorCount === 0, "terminal group did not complete successfully");
  const rawRows = rows.map(entry => {
    const row = object(entry, "invalid published terminal row");
    check(row.passed === true && list(row.exchanges, "missing published terminal exchanges").every(exchange =>
      object(exchange, "invalid published terminal exchange").passed === true), "terminal evidence contains a failed row or exchange");
    return { ...row, errors: [] };
  });
  const verified = inspectRequiredTerminalEvidence({ ...terminals, started: true, errors: [], rows: rawRows }, {
    pins, rows: expectedTerminals, input: loadQuota(resolve(tools, "..")).provenance,
  });
  check(verified.status === "passed", "incomplete or incorrect published terminal evidence");
}

export async function runResponsesCI(output: string, signal: AbortSignal, {
  candidate = candidateSource(process.env), selected,
}: { candidate?: Candidate; selected?: { rows: Inventory; terminals: readonly TerminalRow[] } } = {}) {
  const expected = selected?.rows ?? readInventory();
  const requiredTerminals = selected?.terminals ?? terminalRows;
  check(expected.length > 0 || requiredTerminals.length > 0, "empty required Responses selection");
  const pins = requiredSDKPins();
  let terminals = inspectRequiredTerminalEvidence(undefined, { pins, rows: requiredTerminals });
  const durationsMs: Record<string, number> = {};
  const scratch = mkdtempSync(join(tmpdir(), "gateway-responses-ci-"));
  let evidence: ReturnType<typeof verifyResponsesEvidence> | undefined;
  let diagnostic: string | undefined;
  try {
    const result = await runGatewayConformance(["--lane", requiredFilter.lane, "--backend", requiredFilter.nativeBackend, "--output", scratch], signal, {
      requiredResponsesTerminals: true, rowIDs: selected?.rows.map(row => row.id), terminals: requiredTerminals,
    });
    if (requiredTerminals.length) {
      let terminalReport: unknown;
      try { terminalReport = readJSON(join(result.output, "responses-terminals.json")); }
      catch { check(signal.aborted, "required Responses terminal group evidence is absent"); }
      if (terminalReport !== undefined) {
        terminals = inspectRequiredTerminalEvidence(terminalReport, { pins, rows: requiredTerminals, input: loadQuota(resolve(tools, "..")).provenance });
        if (selected && terminals.status === "passed") {
          for (const rawRow of list(object(terminalReport, "invalid terminal report").rows, "missing terminal rows")) {
            const { id, durationMs } = object(rawRow, "invalid terminal row");
            if (typeof id === "string" && positiveMilliseconds(durationMs)) durationsMs[id] = durationMs;
          }
        }
      }
      check(signal.aborted || terminals.status === "passed", "required Responses terminal group failed; see terminal diagnostics");
    }
    check(!signal.aborted, "Responses replay canceled");
    check(result.passed, "Responses replay failed; see row status above");
    const idsByArtifact = new Map(result.report.rows.map(row => [row.artifact, row.id]));
    evidence = verifyResponsesEvidence({ report: result.report, readRow: name => {
      const raw = readJSON(join(result.output, name));
      const id = idsByArtifact.get(name);
      const duration = phaseDuration(raw);
      if (selected && id && duration !== undefined) durationsMs[id] = duration;
      return raw;
    }, expected, revision: candidate.revision, shard: selected !== undefined });
  } catch (error) {
    diagnostic = error instanceof InvalidEvidence ? error.message : "Responses replay or evidence collection failed";
  } finally {
    try { rmSync(scratch, { recursive: true, force: true }); }
    catch { diagnostic = "Responses scratch cleanup failed"; }
  }
  if (signal.aborted) diagnostic ??= "Responses replay canceled";
  const proof = { version: 1, candidate, filter: requiredFilter, profiles: [backend], expectedRows: expected.map(row => row.id),
    status: diagnostic ? "failed" : "passed", diagnostic, terminals, ...(!diagnostic && evidence) };
  writeFileSync(output, JSON.stringify(proof, null, 2) + "\n", { flag: "wx" });
  if (diagnostic) throw new InvalidEvidence(diagnostic);
  console.log(`Verified ${expected.length} recorded Responses rows and ${terminals.rows.length} terminal rows for ${candidate.revision}.`);
  return { proof, durationsMs };
}

if (import.meta.main) {
  assert.ok(process.argv.length === 3, "expected a new output file");
  const controller = new AbortController();
  const abort = () => controller.abort();
  const interrupts = ["SIGINT", "SIGTERM"] as const;
  for (const interrupt of interrupts) process.on(interrupt, abort);
  const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(12 * 60_000)]);
  runResponsesCI(process.argv[2], signal).catch(error => {
    console.error(error instanceof InvalidEvidence ? error.message : "could not create or publish required Responses evidence");
    process.exitCode = 1;
  }).finally(() => {
    for (const interrupt of interrupts) process.off(interrupt, abort);
  });
}
