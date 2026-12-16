import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test, type TestContext } from "node:test";
import { z } from "zod";
import { hash, publicAttempt } from "./gateway-compatibility-ci.mts";
import { generateReportV2, markdownV2, reportSchemaV2 } from "./gateway-compatibility-report.mts";
import { responsesProducerFingerprint, responsesReport, verifyResponsesSummary } from "./gateway-compatibility-responses.mts";

const source = "753e22911a3706674fc7d111368a19b4d17dcaa7";
const checkout = "bb1a277155915081840a84f8aaf6bb08bd0d5c2c";
const candidate = { revision: checkout, runID: "49830017363", attempt: "1", event: "pull_request" } as const;
const tape = '{"type":"response.completed","response":{"status":"completed"}}\n';
const expandedTape = '{"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call"}]}}\n';
const quotaTape = '{"type":"response.failed","response":{"status":"failed"}}\n';
const at = (second: string) => `2026-12-16T15:20:${second}Z`;
const json = (value: unknown) => Buffer.from(JSON.stringify(value));

function summaryFixture(expanded: boolean) {
  const tapeId = hash(Buffer.from(expanded ? expandedTape : tape));
  const cases = [["text", 1], ["tools", 2], ["schema", 1], ...(expanded ? Array.from({ length: 8 }, (_, i) => [`case-${i}`, 1]) : [])];
  const expected = cases.flatMap(([scenario, turns]) => ["openai-go", "openai-node"].map(client => ({
    id: `inbound/${scenario}/openai-responses/${client}`, turns: Number(turns),
  })));
  const rows = expected.map(({ id, turns }) => {
    const client = id.split("/").at(-1);
    const inputs = Array.from({ length: turns }, (_, i) => ({ name: turns === 1 ? "input.chunks.txt" : `input-${i + 1}.chunks.txt`, sha256: tapeId }));
    const leg = () => ({ transport: "https", sdkInvocations: turns, nativeRequests: turns, credentialMatched: true,
      observations: inputs.map((_, i) => ({ events: 14, interim: 6, terminalStatus: "completed", toolContinuation: i > 0,
        ...(expanded && { functionCalls: 1, sdkRequestMatched: true }) })) });
    return { id, client, clientVersion: client === "openai-go" ? "v4.3.0" : "7.65.0", outcome: "passed", invoked: true,
      fixtureSource: "vercel-adapter-native-jsonl", inputs, publicTransport: "https", direct: leg(), mounted: leg(),
      refusals: [{ method: "POST", authenticated: false, status: 401 }, { method: "GET", authenticated: true, status: 405, allow: "POST" },
        { method: "POST", authenticated: true, status: 400, parameter: "store" }], refusalNativeRequestCount: 0 };
  });
  return { expected, payload: { version: 1, candidate: { ...candidate }, filter: { lane: "inbound", nativeBackend: "openai-responses" },
    profiles: ["openai-responses"], status: "passed", expectedRows: expected.map(row => row.id), rows,
    build: { revision: checkout, host: "platform-test-host", pluginRace: true, hostRace: true, pluginTestTrust: "gatewaytest",
      pluginHostBuildMs: 1, goDriverBuildMs: 1 } } };
}

function gitFixture(t: TestContext, expanded = false) {
  const repo = mkdtempSync(join(tmpdir(), "responses-ci-summary-test-"));
  t.after(() => rmSync(repo, { recursive: true, force: true }));
  const git = (...args: string[]) => execFileSync("git", args, { cwd: repo, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();
  const file = (name: string, content: string | Buffer) => {
    const path = join(repo, name);
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, content);
  };
  const { expected, payload } = summaryFixture(expanded);
  const tools = "test/conformance/tools";
  file(`${tools}/gateway-responses-ci-inventory.json`, json(expected));
  file(`${tools}/package.json`, json({ scripts: { typecheck: "tsc --noEmit" }, dependencies: { openai: "7.65.0" } }));
  file(`${tools}/gateway-responses-ci.mts`, 'export const producer = "reviewed mock";');
  file(`${tools}/gateway-responses-inbound.mts`, 'export const sdkOracle = "reviewed mock";');
  file(".github/workflows/ci.yml", "name: deterministic Actions input\n");
  file("ai-gateway/go.mod", "require (\n\tgithub.com/openai/openai-go/v4 v4.3.0\n)\n");
  for (const row of payload.rows) {
    const dir = `test/conformance/openai/recorded/${row.id.split("/")[1]}`;
    for (const input of row.inputs) file(`${dir}/${input.name}`, expanded ? expandedTape : tape);
    file(`${dir}/expected-requests.jsonl`, row.inputs.map(() => JSON.stringify({ method: "POST", path: "/v1/responses", body: { model: "test-model" } })).join("\n"));
  }
  if (expanded) {
    file("test/conformance/openai/upstream/INDEX.yaml", "openai-error.1: error\n");
    file("test/conformance/openai/upstream/error/input.chunks.txt", quotaTape);
    file("test/conformance/upstream.yaml", `upstream:\n  commit: '${source}'\npackages:\n  '@ai-sdk/openai': 4.0.133\n`);
  }
  git("init", "-q", "-b", "test");
  const commit = (message: string) => {
    git("add", ".");
    git("-c", "user.name=Report Test", "-c", "user.email=report-test@example.invalid", "-c", "commit.gpgSign=false", "commit", "-qm", message);
    return { revision: git("rev-parse", "HEAD"), tree: git("rev-parse", "HEAD^{tree}") };
  };
  return { repo, file, commit, initial: commit("test inventory"), expected, payload };
}

test("summary must match eligible Git inventory and must be body-free at every level", t => {
  const { repo, file, initial: { revision, tree: summaryTree }, expected, payload } = gitFixture(t);
  file("test/conformance/tools/gateway-responses-ci-inventory.json", "[]");
  const verify = (value: unknown) => verifyResponsesSummary(repo, revision, summaryTree, candidate, value);
  assert.deepEqual(verify(payload).map(row => [row.id, row.direct.nativeRequests, row.nativeRequestModel]),
    expected.map(row => [row.id, row.turns, "test-model"]));
  assert.throws(() => verifyResponsesSummary(repo, revision, "0".repeat(40), candidate, payload));
  for (const [label, mutate] of Object.entries({
    "unknown schema": p => { p.version = 2; },
    "different attempt": p => { Object.assign(p.candidate, { attempt: "2" }); },
    "different build identity": p => { p.build.revision = source; },
    "partial row set": p => { p.rows.pop(); },
    "duplicate row ID": p => { p.rows[0] = p.rows[1]; },
    "substituted scenario": p => { p.rows[0].id = p.rows[0].id.replace("/text/", "/imported/"); },
    "duplicate selection ID": p => { p.expectedRows[0] = p.expectedRows[1]; },
    "unknown body field": p => { Object.assign(p.rows[0].direct.observations[0], { body: "not exportable" }); },
    "failed summary with diagnostic": p => { Object.assign(p, { status: "failed", diagnostic: "not exportable" }); },
    "catalog claim": p => { Object.assign(p.rows[0], { routeScope: "catalog" }); },
    "imported or synthetic origin": p => { p.rows[0].fixtureSource = "upstream"; },
    "missing invocation": p => { p.rows[0].invoked = false; },
    "wrong Go SDK": p => { p.rows[0].clientVersion = "v3.111.0"; },
    "wrong Node SDK": p => { p.rows[1].clientVersion = "7.64.0"; },
    "wrong SDK role": p => { p.rows[0].client = "openai-node"; },
    "wrong tape hash": p => { p.rows[0].inputs[0].sha256 = "a".repeat(64); },
    "wrong tape order": p => { p.rows[2].inputs.reverse(); },
    "missing continuation turn": p => { p.rows[2].direct.observations.pop(); p.rows[2].mounted.observations.pop(); },
    "same wrong per-row counts on both legs": p => { p.rows[2].direct.nativeRequests--; p.rows[2].mounted.nativeRequests--; },
    "different leg observations": p => { p.rows[0].mounted.observations[0].interim++; },
    "wrong terminal type": p => { p.rows[0].direct.observations[0].terminalStatus = "incomplete"; },
    "wrong continuation role": p => { p.rows[0].direct.observations[0].toolContinuation = true; p.rows[0].mounted.observations[0].toolContinuation = true; },
    "failed native credential check": p => { p.rows[0].direct.credentialMatched = false; },
    "refusal contact with native": p => { p.rows[0].refusalNativeRequestCount = 1; },
    "refusal absent": p => { p.rows[0].refusals.pop(); },
  } satisfies Record<string, (value: typeof payload) => void>)) {
    const broken = structuredClone(payload);
    mutate(broken);
    assert.throws(() => verify(broken), label);
  }
});

const steps: { name: string; conclusion: string | null; started_at: string | null; completed_at: string | null }[] = [
  { name: "Verify and replay the required recorded Responses inventory", conclusion: "success", started_at: at("01"), completed_at: at("10") },
  { name: "Upload required recorded Responses evidence", conclusion: "success", started_at: at("10"), completed_at: at("12") },
];
const trustedRepo = { id: 1315458055, full_name: "grafana/ai-sdk", private: false };
const run = { id: 42, run_attempt: 1, workflow_id: 322535548, path: ".github/workflows/ci.yml", head_sha: source, event: "pull_request",
  repository: trustedRepo, head_repository: trustedRepo as typeof trustedRepo | null, head_branch: "test", pull_requests: [] as unknown[], run_started_at: at("00"),
  status: "in_progress", conclusion: null as string | null };
const job = { id: 43, name: "direct-conformance-test", run_id: run.id, run_attempt: 1, head_sha: source, conclusion: "success" as string | null, steps };

function artifactFixture(runData: typeof run, revision: string, archive: Buffer, id: number) {
  return { id, name: `gateway-recorded-responses-${revision}-${runData.run_attempt}`, digest: `sha256:${hash(archive)}`,
    size_in_bytes: archive.length, created_at: at("11"), expired: false,
    workflow_run: { id: runData.id, repository_id: trustedRepo.id, head_repository_id: trustedRepo.id, head_sha: runData.head_sha } };
}

function apiFixture({ runData = run, jobData = job, artifacts = [], archive = Buffer.alloc(0), log = "",
  artifactId = 44, tree = source, checkoutRevision = checkout, checkoutTree = tree, secondParent = runData.head_sha, gitRecords = {} }: {
  runData?: typeof run; jobData?: typeof job; artifacts?: ReturnType<typeof artifactFixture>[]; archive?: Buffer; artifactId?: number; log?: string;
  tree?: string; checkoutRevision?: string; checkoutTree?: string; secondParent?: string; gitRecords?: Record<string, unknown>;
} = {}) {
  const requests: string[] = [];
  const api = (path: string) => {
    requests.push(path);
    assert.ok(path.startsWith("repos/grafana/ai-sdk/"));
    if (path.endsWith("/jobs?per_page=100")) return json([{ jobs: [jobData] }]);
    if (path.endsWith(`/runs/${runData.id}/artifacts?per_page=100`)) return json([{ artifacts }]);
    if (path.endsWith(`/jobs/${jobData.id}/logs`)) return Buffer.from(log);
    const selected = artifacts.find(artifact => path.endsWith(`/artifacts/${artifact.id}`));
    if (selected) return json(selected);
    const relative = path.replace(/^repos\/grafana\/ai-sdk\//, "");
    if (Object.hasOwn(gitRecords, relative)) return json(gitRecords[relative]);
    if (path.endsWith(`/git/commits/${runData.head_sha}`)) return json({ sha: runData.head_sha, tree: { sha: tree }, parents: [] });
    if (path.endsWith(`/git/commits/${checkoutRevision}`)) return json({ sha: checkoutRevision, tree: { sha: checkoutTree }, parents: [{ sha: "0".repeat(40) }, { sha: secondParent }] });
    if (path.endsWith(`/artifacts/${artifactId}/zip`)) return archive;
    if (/\/attempts\/\d+$/.test(path)) return json(runData);
    throw new Error(`unexpected API request: ${path}`);
  };
  return { requests, attempt: (attempt = runData.run_attempt) => publicAttempt(runData.id, attempt, api),
    make: (attempt = runData.run_attempt) => generateReportV2("unused", publicAttempt(runData.id, attempt, api)) };
}

function zipSummary(t: TestContext, payload: unknown, extra = false) {
  const path = mkdtempSync(join(tmpdir(), "responses-ci-archive-test-"));
  t.after(() => rmSync(path, { recursive: true, force: true }));
  writeFileSync(join(path, "evidence.json"), json(payload));
  if (extra) writeFileSync(join(path, "unpublished.json"), "{}");
  execFileSync("zip", ["-q", "archive.zip", "evidence.json", ...(extra ? ["unpublished.json"] : [])], { cwd: path });
  return readFileSync(join(path, "archive.zip"));
}

function replayAttempt(t: TestContext, fixture: ReturnType<typeof gitFixture>, commit = fixture.initial, runData = run,
  checkoutRevision = checkout, extra = false, patch: Record<string, unknown> = {}) {
  runData = { ...runData, head_sha: commit.revision };
  const receipt = { ...fixture.payload, ...patch, candidate: { revision: checkoutRevision, runID: String(runData.id), attempt: String(runData.run_attempt), event: runData.event },
    build: { ...fixture.payload.build, revision: checkoutRevision } };
  const archive = zipSummary(t, receipt, extra);
  const attemptOffset = 1000 * (runData.run_attempt - 1);
  const artifact = artifactFixture(runData, checkoutRevision, archive, runData.id + attemptOffset + 2);
  const checkoutAction = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1";
  const uploadAction = "actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9";
  const checkoutStep = { name: `Run ${checkoutAction}`, conclusion: "success", started_at: at("00"), completed_at: at("00") };
  const log = [
    `${at("00")} ##[group]Run ${checkoutAction}`,
    `${at("00")} [command]/usr/bin/git log -1 --format=%H`,
    `${at("00")} ${checkoutRevision}`,
    `${at("10")} ##[group]Run ${uploadAction}`,
    `${at("11")} SHA256 digest of uploaded artifact is ${hash(archive)}`,
    `${at("11")} Artifact ${artifact.name} successfully finalized. Artifact ID ${artifact.id}`,
  ].join("\n");
  return { artifact, archive, artifactId: artifact.id, artifacts: [artifact], tree: commit.tree, checkoutRevision, runData, log,
    jobData: { ...job, id: runData.id + attemptOffset + 1, run_id: runData.id, head_sha: runData.head_sha,
      run_attempt: runData.run_attempt, steps: [checkoutStep, ...steps] } };
}

test("v2 selects Direct evidence without reusing an earlier attempt or requiring the rest of the workflow", () => {
  const preEnrollment = apiFixture({ jobData: { ...job, steps: [] } });
  const report = preEnrollment.make();
  assert.equal(report.workflowStatus, "in_progress");
  assert.equal(report.recordedInbound, null);
  assert.equal(report.responses.status, "not-run");
  assert.equal(report.responses.evidenceKind, null);
  assert.deepEqual(report.responses.rows, []);
  assert.ok(!preEnrollment.requests.some(req => req.includes("artifacts")));
  const text = markdownV2(report);
  assert.match(text, /Not evaluated: the workflow attempt has not completed/);
  assert.match(text, /Responses — no admitted evidence/);
  assert.doesNotMatch(text, /published CI-verified summary|CI checked raw/);
  assert.deepEqual(z.toJSONSchema(reportSchemaV2).properties?.schemaVersion, { type: "number", const: 2 });

  assert.throws(() => apiFixture().make(2), /attempt mismatch/);
  assert.throws(() => apiFixture({ jobData: { ...job, run_attempt: 2 } }).make(), /job mismatch/);
  assert.throws(() => apiFixture({ runData: { ...run, workflow_id: 1 } }).make());
  assert.equal(apiFixture({ jobData: { ...job, name: "Gateway conformance" } }).make().responses.status, "not-run");
  assert.equal(apiFixture({ jobData: { ...job, steps: [{ ...steps[0], conclusion: "failure" }, steps[1]] } }).make().responses.status, "failed");
  assert.equal(apiFixture({ jobData: { ...job, steps: [steps[0], { ...steps[1], conclusion: "skipped" }] } }).make().responses.status, "evidence-unavailable");
});

test("pending replay, upload or Direct job is not an absent replay or failed archive", () => {
  for (const [jobData, replay, upload] of [
    [{ ...job, conclusion: null, steps: [{ ...steps[0], conclusion: null, completed_at: null },
      { ...steps[1], conclusion: null, started_at: null, completed_at: null }] }, "pending", "pending"],
    [{ ...job, conclusion: null, steps: [steps[0], { ...steps[1], conclusion: null, completed_at: null }] }, "success", "pending"],
    [{ ...job, conclusion: null }, "success", "success"],
  ] satisfies [typeof job, string, string][]) {
    const ci = apiFixture({ jobData });
    const report = ci.make();
    assert.equal(report.responses.status, "pending");
    assert.equal(report.responses.stepConclusion, replay);
    assert.equal(report.responses.uploadConclusion, upload);
    assert.equal(report.responses.evidenceKind, null);
    assert.match(markdownV2(report), /Evidence status: \*\*pending\*\*/);
    assert.ok(!ci.requests.some(req => req.includes("artifacts")));
  }
  const queued = apiFixture({ runData: { ...run, status: "queued" }, jobData: { ...job, conclusion: null, steps: [] } });
  const queuedReport = queued.make().responses;
  assert.equal(queuedReport.status, "pending");
  assert.equal(queuedReport.stepConclusion, "absent");
  assert.equal(queuedReport.uploadConclusion, "absent");
  assert.ok(!queued.requests.some(req => req.includes("artifacts")));

  for (const conclusion of ["failure", "cancelled", "skipped"]) {
    const terminalUpload = apiFixture({ jobData: { ...job, conclusion: null, steps: [steps[0], { ...steps[1], conclusion }] } });
    const { responses } = terminalUpload.make();
    assert.equal(responses.status, "evidence-unavailable");
    assert.equal(responses.uploadConclusion, conclusion);
    assert.equal(responses.limitation, "upload-step-did-not-pass");
    assert.ok(!terminalUpload.requests.some(req => req.includes("artifacts")));
  }
  const skipped = apiFixture({ jobData: { ...job, steps: steps.map(step => ({ ...step, conclusion: "skipped" })) } }).make();
  assert.equal(skipped.responses.status, "not-run");
  assert.equal(skipped.responses.stepConclusion, "skipped");
  assert.equal(skipped.responses.replayCompletedAt, null);
  assert.doesNotMatch(markdownV2(skipped), /replay finished/);
});

test("the reviewed producer admits independent attempts and candidate commits", t => {
  const fixture = gitFixture(t);
  const trusted = { [responsesProducerFingerprint(fixture.repo, fixture.initial.revision)]: "initial" as const };
  const first = replayAttempt(t, fixture);
  fixture.file("README.md", "A change outside the producer contract.\n");
  fixture.file("test/conformance/tools/gateway-compatibility-report.mts", "export {};\n");
  const second = replayAttempt(t, fixture, fixture.commit("unrelated changes"), { ...run, id: 84, run_attempt: 2 }, "c".repeat(40));
  assert.notEqual(first.runData.head_sha, second.runData.head_sha);
  assert.notEqual(first.artifact.digest, second.artifact.digest);
  const rerun = replayAttempt(t, fixture, fixture.initial, { ...run, run_attempt: 2 });
  for (const input of [first, second, { ...rerun, artifacts: [first.artifact, rerun.artifact] }]) {
    const api = apiFixture(input);
    const result = responsesReport(fixture.repo, api.attempt(), trusted);
    assert.equal(result.status, "passed");
    assert.equal(result.evidenceKind, "ci-verified-recorded-summary");
    assert.equal(result.jobId, input.jobData.id);
    assert.equal(result.checkoutRevision, input.checkoutRevision);
    assert.deepEqual(result.artifact, { id: input.artifact.id, sha256: hash(input.archive) });
    assert.equal(result.expectedRows, 6);
    assert.equal(result.rows.reduce((total, row) => total + row.direct.nativeRequests, 0), 8);
    assert.equal(result.rows.reduce((total, row) => total + row.mounted.nativeRequests, 0), 8);
    assert.deepEqual(api.requests.filter(req => req.includes("/artifacts/")), [
      `repos/grafana/ai-sdk/actions/artifacts/${input.artifact.id}`, `repos/grafana/ai-sdk/actions/artifacts/${input.artifact.id}/zip`,
    ]);
  }
  const missingRerun = apiFixture({ ...rerun, artifacts: [first.artifact] });
  assert.equal(responsesReport(fixture.repo, missingRerun.attempt(), trusted).status, "evidence-unavailable");
  assert.ok(!missingRerun.requests.some(req => req.endsWith(`/artifacts/${first.artifact.id}`) || req.endsWith("/zip")));
});

test("changed producer inputs, fork, non-main push and cancellation do not query the archive", t => {
  const fixture = gitFixture(t);
  const trusted = { [responsesProducerFingerprint(fixture.repo, fixture.initial.revision)]: "initial" as const };
  const first = replayAttempt(t, fixture);
  const verify = (input: Parameters<typeof apiFixture>[0], reason: string) => {
    const api = apiFixture(input);
    const result = responsesReport(fixture.repo, api.attempt(), trusted);
    assert.equal(result.limitation, reason);
    assert.equal(result.evidenceKind, null);
    assert.ok(!api.requests.some(req => req.includes("artifacts") || (reason !== "unreviewed-producer" && req.endsWith("/logs"))));
  };
  verify({ ...first, runData: { ...first.runData, head_repository: { ...trustedRepo, id: 1, full_name: "fork/ai-sdk" } } }, "untrusted-head-repository");
  verify({ ...first, runData: { ...first.runData, head_repository: null } }, "untrusted-head-repository");
  verify({ ...first, runData: { ...first.runData, event: "push" } }, "ineligible-push-ref");
  verify({ ...first, runData: { ...first.runData, status: "completed", conclusion: "cancelled" } }, "workflow-cancelled");
  fixture.file("test/conformance/tools/gateway-responses-inbound.mts", 'export const sdkOracle = "materially changed";');
  verify(replayAttempt(t, fixture, fixture.commit("alter observer")), "unreviewed-producer");
  fixture.file("test/conformance/tools/gateway-responses-inbound.mts", 'export const sdkOracle = "reviewed mock";');
  fixture.file(".github/workflows/ci.yml", "name: different command provenance\n");
  verify(replayAttempt(t, fixture, fixture.commit("alter workflow")), "unreviewed-producer");
  fixture.file(".github/workflows/ci.yml", "name: deterministic Actions input\n");
  fixture.file("test/conformance/config_test.go", "package conformance\n");
  verify(replayAttempt(t, fixture, fixture.commit("change pre-verification executable")), "unreviewed-producer");
  rmSync(join(fixture.repo, "test/conformance/config_test.go"));
  fixture.file("mise.local.toml", "[env]\nPROOF_TEST = 'different'\n");
  verify(replayAttempt(t, fixture, fixture.commit("change setup configuration")), "unreviewed-producer");
  rmSync(join(fixture.repo, "mise.local.toml"));
  const impostor = "test/conformance/tools/gateway-compatibility-side-effect/preflight_test.go";
  fixture.file(impostor, 'package preflight\nimport "testing"\nfunc TestEarlierStep(t *testing.T) {}\n');
  verify(replayAttempt(t, fixture, fixture.commit("add code under a reporter-prefixed path")), "unreviewed-producer");
  rmSync(join(fixture.repo, impostor));
  symlinkSync("package.json", join(fixture.repo, "test/conformance/tools/gateway-compatibility-report.mts"));
  verify(replayAttempt(t, fixture, fixture.commit("replace an exempt path with a symlink")), "unreviewed-producer");
});

test("Responses artifact provenance fails closed before projection", t => {
  const fixture = gitFixture(t);
  const trusted = { [responsesProducerFingerprint(fixture.repo, fixture.initial.revision)]: "initial" as const };
  const input = replayAttempt(t, fixture);
  const { artifact } = input;
  for (const options of [
    { artifacts: [] }, { artifacts: [{ ...artifact, expired: true }] },
    { artifacts: [{ ...artifact, created_at: at("09") }] }, { artifacts: [{ ...artifact, name: artifact.name.replace(/-1$/, "-2") }] },
    { artifacts: [{ ...artifact, digest: `sha256:${"a".repeat(64)}` }] },
    { artifacts: [{ ...artifact, workflow_run: { ...artifact.workflow_run, id: 1 } }] },
    { log: "" }, { log: input.log.replace("Run actions/upload-artifact", "Run unknown/upload-artifact") },
    { log: input.log.replace(artifact.name, artifact.name.replace(/-1$/, "-2")) },
    { log: input.log.replace(`${at("11")} SHA256`, `${at("09")} SHA256`) },
    { log: input.log.replace(`${at("00")} ${checkout}`, `${at("00")} ${"a".repeat(40)}`) },
    { artifacts: [{ ...artifact, workflow_run: { ...artifact.workflow_run, head_repository_id: 1 } }] },
    { checkoutTree: checkout }, { secondParent: checkout },
  ]) {
    const ci = apiFixture({ ...input, ...options });
    const result = responsesReport(fixture.repo, ci.attempt(), trusted);
    assert.equal(result.status, "evidence-unavailable");
    assert.ok(!ci.requests.some(req => req.endsWith("/zip")));
  }
  for (const options of [{ ...input, archive: Buffer.alloc(input.archive.length) }, replayAttempt(t, fixture, fixture.initial, run, checkout, true)]) {
    const ci = apiFixture(options);
    const result = responsesReport(fixture.repo, ci.attempt(), trusted);
    assert.equal(result.status, "evidence-unavailable");
    assert.equal(result.evidenceKind, null);
    assert.ok(ci.requests.some(req => req.endsWith("/zip")));
  }
});


function terminalFixture() {
  const scenarios = ["imported-quota", "late-failure", "native-failure-omitted", "incomplete-length", "incomplete-content-filter",
    "transport-truncated", "caller-canceled", "route-deadline"];
  return { status: "passed", groupErrorCount: 0, publicPath: "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/test/v1/responses",
    input: { fixture: "openai-error.1", input: "input.chunks.txt", sha256: hash(Buffer.from(quotaTape)), commit: source, version: "4.0.133" },
    rows: scenarios.flatMap(scenario => ["openai-go", "openai-node"].map(driver => {
      const sdk = driver === "openai-go" ? "eof" : "resolved";
      const leg = (observation: Record<string, unknown>) => ({ side: "mounted", stage: "complete", invoked: true, nativeRequests: 1,
        status: 200, sdk, wireEnd: "eof", wireTerminals: [] as string[], passed: true, ...observation });
      const exchanges = scenario === "imported-quota" ? [
        leg({ side: "direct", sdk: "stream-error", wireTerminals: ["response.failed"], errorCode: "insufficient_quota" }),
        leg({ status: 429, sdk: "http-error", errorCode: "rate_limit_exceeded" }),
      ] : scenario === "transport-truncated" ? [
        leg({ side: "direct", sdk: "transport-error", wireEnd: "interrupted" }),
        leg({ wireTerminals: ["response.failed"], errorCode: "upstream_error" }),
      ] : [leg(scenario === "caller-canceled" ? { sdk: "aborted", wireEnd: "interrupted", backendDisconnected: true }
        : scenario === "route-deadline" ? { backendDisconnected: true }
        : scenario.startsWith("incomplete-") ? { wireTerminals: ["response.incomplete"],
          incompleteReason: scenario === "incomplete-length" ? "max_output_tokens" : "content_filter" }
        : { wireTerminals: ["response.failed"], errorCode: scenario === "late-failure" ? "unavailable" : "upstream_error" })];
      return { id: `responses-terminal/${scenario}/${driver}`, scenario, source: scenario === "imported-quota" ? "upstream" : "synthetic",
        driver, sdkVersion: driver === "openai-go" ? "v4.3.0" : "7.65.0", passed: true, exchanges };
    })) };
}

test("expanded success is a separate strict contract; it cannot admit terminal claims", t => {
  const fixture = gitFixture(t, true);
  const fingerprint = responsesProducerFingerprint(fixture.repo, fixture.initial.revision);
  const input = replayAttempt(t, fixture);
  const report = (attempt: ReturnType<typeof replayAttempt>, flavor: "initial" | "recorded-breadth") =>
    responsesReport(fixture.repo, apiFixture(attempt).attempt(), { [fingerprint]: flavor });
  assert.equal(report(input, "recorded-breadth").rows.length, 22);
  assert.equal(report(input, "recorded-breadth").terminals, undefined);
  assert.equal(report(input, "initial").status, "evidence-unavailable");
  assert.equal(report(replayAttempt(t, fixture, fixture.initial, run, checkout, false, { terminals: terminalFixture() }), "recorded-breadth").status,
    "evidence-unavailable");
  const rows = structuredClone(fixture.payload.rows);
  for (const leg of [rows[0].direct, rows[0].mounted]) leg.observations[0].functionCalls = 0;
  assert.equal(report(replayAttempt(t, fixture, fixture.initial, run, checkout, false, { rows }), "recorded-breadth").status, "evidence-unavailable");
  for (const leg of [rows[0].direct, rows[0].mounted]) {
    leg.observations[0].functionCalls = 1;
    delete leg.observations[0].sdkRequestMatched;
  }
  assert.equal(report(replayAttempt(t, fixture, fixture.initial, run, checkout, false, { rows }), "recorded-breadth").status, "evidence-unavailable");
});

test("terminal evidence must match the import and every HTTP, SDK, raw and interrupted leg", t => {
  const fixture = gitFixture(t, true);
  const producers = { [responsesProducerFingerprint(fixture.repo, fixture.initial.revision)]: "terminals" as const };
  const report = (patch: Record<string, unknown>) => responsesReport(fixture.repo,
    apiFixture(replayAttempt(t, fixture, fixture.initial, run, checkout, false, patch)).attempt(), producers);
  const value = terminalFixture();
  const accepted = report({ terminals: value });
  assert.equal(accepted.rows.length, 22);
  assert.equal(accepted.terminals?.rows.length, 16);
  assert.equal(accepted.terminals.rows.filter(row => row.source === "upstream").length, 2);
  assert.equal(accepted.terminals.rows.flatMap(row => row.exchanges).length, 20);
  const unread = structuredClone(value);
  Object.assign(unread.rows[0].exchanges[0], { wireEnd: "unread", wireTerminals: [] });
  assert.deepEqual(report({ terminals: unread }).terminals?.rows[0].exchanges[0].wireTerminals, []);
  assert.equal(report({}).status, "evidence-unavailable");
  for (const [label, mutate] of Object.entries({
    "lost row": value => { value.rows.pop(); },
    "mixed row": value => { value.rows[1] = value.rows[0]; },
    "lost terminal event": value => { value.rows[2].exchanges[0].wireTerminals = []; },
    "mixed driver": value => { value.rows[0].driver = "openai-node"; },
    "wrong SDK pin": value => { value.rows[0].sdkVersion = "v3.111.0"; },
    "wrong side": value => { value.rows[0].exchanges.reverse(); },
    "wrong route": value => { value.publicPath = "/catalog/v1/responses"; },
    "quota status concealed": value => { value.rows[0].exchanges[1].status = 200; },
    "wrong SDK outcome": value => { value.rows[2].exchanges[0].sdk = "resolved"; },
    "wrong wire end": value => { value.rows[2].exchanges[0].wireEnd = "interrupted"; },
    "wrong mapped error code": value => { Object.assign(value.rows[2].exchanges[0], { errorCode: "upstream_error" }); },
    "wrong incomplete reason": value => { Object.assign(value.rows.find(row => row.scenario === "incomplete-length")!.exchanges[0], { incompleteReason: "content_filter" }); },
    "cancellation without backend disconnect": value => { delete (value.rows.find(row => row.scenario === "caller-canceled")!.exchanges[0] as Record<string, unknown>).backendDisconnected; },
    "synthetic incomplete presented as an import": value => { value.rows.find(row => row.scenario === "incomplete-length")!.source = "upstream"; },
    "wrong import tape": value => { value.input.sha256 = "a".repeat(64); },
    "wrong import commit": value => { value.input.commit = "a".repeat(40); },
    "wrong import package version": value => { value.input.version = "4.0.132"; },
    "unknown producer claim": value => { Object.assign(value, { raw: "do not report" }); },
  } satisfies Record<string, (data: typeof value) => void>)) {
    const broken = structuredClone(value);
    mutate(broken);
    const result = report({ terminals: broken });
    assert.equal(result.status, "evidence-unavailable", label);
    assert.equal(result.terminals, undefined, label);
    assert.deepEqual(result.rows, [], label);
  }
});

test("a different-tree terminal checkout requires exact signed GitHub and canonical PR graph evidence", t => {
  const fixture = gitFixture(t, true);
  const sourceOnly = mkdtempSync(join(tmpdir(), "responses-ci-source-only-"));
  t.after(() => rmSync(sourceOnly, { recursive: true, force: true }));
  execFileSync("git", ["clone", "--quiet", "--no-local", "--no-checkout", fixture.repo, sourceOnly]);
  fixture.file("mise.local.toml", "other reviewed execution inputs");
  const tested = fixture.commit("different checkout tree");
  const producers = { [responsesProducerFingerprint(fixture.repo, tested.revision)]: "terminals" as const };
  const base = "a".repeat(40);
  const baseMerge = "b".repeat(40);
  const baseParent = "c".repeat(40);
  const pr = { number: 57, base: { ref: "base", sha: base, repo: trustedRepo },
    head: { ref: run.head_branch, sha: fixture.initial.revision, repo: trustedRepo } };
  const input = replayAttempt(t, fixture, fixture.initial, { ...run, pull_requests: [pr] }, tested.revision, false, { terminals: terminalFixture() });
  const receipt = input.log.replace(`${at("00")} [command]/usr/bin/git log`,
    `${at("00")} [command]/usr/bin/git -c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules --depth=1 origin +${tested.revision}:refs/remotes/pull/57/merge\n${at("00")} [command]/usr/bin/git log`);
  const commit = (sha: string, tree: string, parents: string[]) => ({ sha, tree: { sha: tree },
    parents: parents.map(sha => ({ sha })), committer: { name: "GitHub", email: "noreply@github.com" },
    verification: { verified: true, reason: "valid" } });
  const signedSource = commit(fixture.initial.revision, fixture.initial.tree, []);
  const outer = commit(tested.revision, tested.tree, [baseMerge, fixture.initial.revision]);
  const inner = commit(baseMerge, "d".repeat(40), [baseParent, base]);
  const associated = (value: typeof outer) => ({ sha: value.sha, committer: { login: "web-flow" },
    commit: { tree: value.tree, verification: value.verification }, parents: value.parents });
  const graph = (outerCommit = outer, innerCommit = inner) => ({
    [`git/commits/${signedSource.sha}`]: signedSource,
    [`git/commits/${outerCommit.sha}`]: outerCommit, [`commits/${outerCommit.sha}`]: associated(outerCommit),
    [`git/commits/${innerCommit.sha}`]: innerCommit, [`commits/${innerCommit.sha}`]: associated(innerCommit),
  });
  const ci = apiFixture({ ...input, log: receipt, gitRecords: graph() });
  const good = responsesReport(fixture.repo, ci.attempt(), producers);
  assert.equal(good.status, "passed");
  assert.equal(good.checkoutRevision, tested.revision);
  assert.equal(good.checkoutTree, tested.tree);
  assert.deepEqual(good.testedMerge, { pullRequest: 57, baseRevision: baseMerge, baseSourceRevision: base });
  const text = markdownV2({ ...apiFixture().make(), sourceRevision: fixture.initial.revision, responses: good });
  assert.match(text, /not the standalone head/);
  assert.match(text, /Responses terminal boundaries/);
  assert.ok(text.includes(`/tree/${tested.revision}/test/conformance/openai/recorded/`));
  assert.throws(() => ci.attempt().checkoutTree(tested.revision), /same-tree/, "legacy proof is never relaxed");
  const missing = apiFixture({ ...input, log: receipt, gitRecords: graph() });
  const missingCheckout = responsesReport(sourceOnly, missing.attempt(), producers);
  assert.equal(missingCheckout.limitation, "tested-checkout-unavailable");
  assert.deepEqual(missingCheckout.rows, []);
  assert.equal(missingCheckout.testedMerge, undefined);
  assert.ok(!missing.requests.some(request => request.includes("/artifacts/")));
  const graphCases = [
    graph({ ...outer, parents: [{ sha: baseMerge }, { sha: baseParent }] }),
    graph({ ...outer, parents: [{ sha: baseParent }, { sha: fixture.initial.revision }] }),
    graph(outer, { ...inner, parents: [{ sha: baseParent }, { sha: baseParent }] }),
    graph({ ...outer, tree: { sha: "e".repeat(40) } }),
    { ...graph(), [`commits/${outer.sha}`]: { ...associated(outer), committer: { login: "contributor" } } },
    { ...graph(), [`git/commits/${signedSource.sha}`]: { ...signedSource, verification: { verified: false, reason: "unsigned" } } },
  ];
  for (const inputControl of [
    ...graphCases.map(gitRecords => ({ ...input, log: receipt, gitRecords })),
    { ...input, log: receipt.replace("pull/57/merge", "pull/58/merge"), gitRecords: graph() },
    { ...input, log: receipt, gitRecords: graph(), runData: { ...input.runData, pull_requests: [{ ...pr, base: { ...pr.base, repo: { id: 1 } } }] } },
  ]) {
    const ci = apiFixture(inputControl);
    const rejected = responsesReport(fixture.repo, ci.attempt(), producers);
    assert.equal(rejected.limitation, "checkout-attribution-unverified");
    assert.equal(rejected.testedMerge, undefined);
    assert.equal(rejected.terminals, undefined);
    assert.ok(!ci.requests.some(request => request.endsWith("/zip")));
  }
  assert.equal(responsesReport(fixture.repo, ci.attempt(), {}).limitation, "unreviewed-producer");
});
