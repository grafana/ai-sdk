import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { z } from "zod";
import { hash, publicAttempt } from "./gateway-compatibility-ci.mts";
import { generateReportV2, markdownV2, reportSchemaV2 } from "./gateway-compatibility-report.mts";
import { verifyResponsesSummary } from "./gateway-compatibility-responses.mts";

const source = "753e22911a3706674fc7d111368a19b4d17dcaa7";
const checkout = "bb1a277155915081840a84f8aaf6bb08bd0d5c2c";
const candidate = { revision: checkout, runID: "49830017363", attempt: "1", event: "pull_request" } as const;
const tape = '{"type":"response.completed","response":{"status":"completed"}}\n';
const tapeId = hash(Buffer.from(tape));
const at = (second: string) => `2026-12-16T15:20:${second}Z`;
const json = (value: unknown) => Buffer.from(JSON.stringify(value));

function summaryFixture() {
  const expected = [["text", 1], ["tools", 2]].flatMap(([scenario, turns]) => ["openai-go", "openai-node"].map(client => ({
    id: `inbound/${scenario}/openai-responses/${client}`, turns: Number(turns),
  })));
  const rows = expected.map(({ id, turns }) => {
    const client = id.split("/").at(-1);
    const inputs = Array.from({ length: turns }, (_, i) => ({ name: turns === 1 ? "input.chunks.txt" : `input-${i + 1}.chunks.txt`, sha256: tapeId }));
    const leg = () => ({ transport: "https", sdkInvocations: turns, nativeRequests: turns, credentialMatched: true,
      observations: inputs.map((_, i) => ({ events: 14, interim: 6, terminalStatus: "completed", toolContinuation: i > 0 })) });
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

test("summary must match eligible Git inventory and must be body-free at every level", t => {
  const repo = mkdtempSync(join(tmpdir(), "responses-ci-summary-test-"));
  t.after(() => rmSync(repo, { recursive: true, force: true }));
  const git = (...args: string[]) => execFileSync("git", args, { cwd: repo, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();
  const file = (name: string, content: string | Buffer) => {
    const path = join(repo, name);
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, content);
  };
  const { expected, payload } = summaryFixture();
  const tools = "test/conformance/tools";
  file(`${tools}/gateway-responses-ci-inventory.json`, json(expected));
  file(`${tools}/package.json`, json({ dependencies: { openai: "7.65.0" } }));
  file("ai-gateway/go.mod", "require (\n\tgithub.com/openai/openai-go/v4 v4.3.0\n)\n");
  for (const row of payload.rows) {
    const dir = `test/conformance/openai/recorded/${row.id.split("/")[1]}`;
    for (const input of row.inputs) file(`${dir}/${input.name}`, tape);
    file(`${dir}/expected-requests.jsonl`, row.inputs.map(() => JSON.stringify({ method: "POST", path: "/v1/responses", body: { model: "test-model" } })).join("\n"));
  }
  git("init", "-q", "-b", "test");
  git("add", ".");
  git("-c", "user.name=Report Test", "-c", "user.email=report-test@example.invalid", "-c", "commit.gpgSign=false", "commit", "-qm", "test inventory");
  const summaryTree = git("rev-parse", "HEAD^{tree}");
  const revision = git("rev-parse", "HEAD");
  file(`${tools}/gateway-responses-ci-inventory.json`, "[]");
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
const digest = "50a4833e1f36195f1d2a0d7c586e54a934991042c925ff22c5d1a584c5e53b02";
const run = { id: 49830017363, run_attempt: 1, workflow_id: 322535548, path: ".github/workflows/ci.yml", head_sha: source, event: "pull_request",
  repository: { id: 1315458055, full_name: "grafana/ai-sdk", private: false }, run_started_at: at("00"), status: "in_progress", conclusion: null as string | null };
const job = { id: 153535337734, name: "direct-conformance-test", run_id: run.id, run_attempt: 1, head_sha: source, conclusion: "success" as string | null, steps };
const artifact = { id: 17016555049, name: `gateway-recorded-responses-${checkout}-1`, digest: `sha256:${digest}`, size_in_bytes: 1246,
  created_at: at("11"), expired: false, workflow_run: { id: run.id, repository_id: 1315458055, head_sha: source } };

function apiFixture({ runData = run, jobData = job, artifacts = [artifact], sameTree = true } = {}) {
  const requests: string[] = [];
  const api = (path: string) => {
    requests.push(path);
    assert.ok(path.startsWith("repos/grafana/ai-sdk/"));
    if (path.endsWith("/jobs?per_page=100")) return json([{ jobs: [jobData] }]);
    if (path.endsWith("/artifacts?per_page=100")) return json([{ artifacts }]);
    if (path.endsWith(`/git/commits/${source}`)) return json({ sha: source, tree: { sha: source }, parents: [] });
    if (path.endsWith(`/git/commits/${checkout}`)) return json({ sha: checkout, tree: { sha: sameTree ? source : checkout }, parents: [{ sha: checkout }, { sha: source }] });
    if (path.endsWith("/zip")) return Buffer.alloc(1246);
    if (/\/attempts\/\d+$/.test(path)) return json(runData);
    throw new Error(`unexpected API request: ${path}`);
  };
  return { requests, make: (attempt = 1) => generateReportV2("unused", publicAttempt(run.id, attempt, api)) };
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

  const anotherAttempt = apiFixture({ runData: { ...run, run_attempt: 2 }, jobData: { ...job, run_attempt: 2 } });
  assert.equal(anotherAttempt.make(2).responses.limitation, "attempt-not-audited");
  assert.ok(!anotherAttempt.requests.some(req => req.includes("artifacts")));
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

test("Responses artifact provenance fails closed before projection", () => {
  for (const artifacts of [[], [artifact, artifact], [{ ...artifact, id: 1 }], [{ ...artifact, expired: true }],
    [{ ...artifact, created_at: at("09") }], [{ ...artifact, digest: `sha256:${"a".repeat(64)}` }],
    [{ ...artifact, workflow_run: { ...artifact.workflow_run, id: 1 } }]]) {
    const ci = apiFixture({ artifacts });
    assert.equal(ci.make().responses.status, "evidence-unavailable");
    assert.ok(!ci.requests.some(req => req.endsWith("/zip")));
  }
  const wrongCheckout = apiFixture({ sameTree: false });
  assert.equal(wrongCheckout.make().responses.status, "evidence-unavailable");
  assert.ok(!wrongCheckout.requests.some(req => req.endsWith("/zip")));
  const wrongBytes = apiFixture();
  const report = wrongBytes.make();
  assert.equal(report.responses.status, "evidence-unavailable");
  assert.equal(report.responses.evidenceKind, null);
  assert.doesNotMatch(markdownV2(report), /published CI-verified summary|CI checked raw/);
  assert.ok(wrongBytes.requests.some(req => req.endsWith("/actions/artifacts/17016555049/zip")));
});
