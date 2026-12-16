import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { test } from "node:test";
import { z } from "zod";
import { parseRequestSnapshots } from "./common.mts";
import { attemptEvidence, hash } from "./gateway-compatibility-ci.mts";
import { generateReport, markdown, reportSchema } from "./gateway-compatibility-report.mts";
import { discoverGatewayInventory } from "./gateway-conformance.mts";
import { identityOnly, selector } from "./gateway-conformance-report.mts";

const root = resolve(import.meta.dirname, "..");
const repository = resolve(root, "../..");
const git = (ref: string) => execFileSync("git", ["rev-parse", ref], { cwd: repository, encoding: "utf8" }).trim();
const revision = git("HEAD");
const tree = git("HEAD^{tree}");
const json = (value: unknown) => Buffer.from(JSON.stringify(value));
const log = "secret-[not-an-evidence-link](javascript:invalid)";
const at = (second: string) => `2026-12-16T14:00:${second}Z`;
const run = { id: 7, run_attempt: 2, workflow_id: 322535548, path: ".github/workflows/ci.yml", head_sha: revision,
  repository: { id: 1315458055, full_name: "grafana/ai-sdk", private: false }, event: "push", status: "completed", conclusion: "success", run_started_at: at("02") };
const steps = [
  { name: "Verify and replay the full recorded inbound inventory", conclusion: "success", started_at: at("04"), completed_at: at("08") },
  { name: "Upload recorded inbound reports", conclusion: "success", started_at: at("08"), completed_at: at("10") },
];
const job = { name: "Gateway conformance", id: 8, run_id: 7, run_attempt: 2, head_sha: revision, conclusion: "success", steps };

function apiFixture({ runData = run, jobData = job, archive, changeArtifacts = (items: object[]) => items, candidateTree = tree,
  checkoutTree = candidateTree, mergeParent = runData.head_sha }:
  { runData?: typeof run; jobData?: typeof job; archive?: Buffer; changeArtifacts?: (items: object[]) => object[];
    candidateTree?: string; checkoutTree?: string; mergeParent?: string } = {}) {
  const synthetic = "f".repeat(40);
  const artifact = archive && { id: 9, name: "gateway-inbound-platform-host", digest: `sha256:${hash(archive)}`, created_at: at("09"),
    size_in_bytes: archive.length, expired: false, workflow_run: { id: 7, repository_id: 1315458055, head_sha: runData.head_sha } };
  return (endpoint: string) => {
    assert.ok(endpoint.startsWith("repos/grafana/ai-sdk/"));
    if (endpoint.endsWith("/runs/7/attempts/2")) return json(runData);
    if (endpoint.endsWith("/attempts/2/jobs?per_page=100")) return json([{ jobs: [jobData] }]);
    if (endpoint.endsWith("/runs/7/artifacts?per_page=100")) {
      return json([{ artifacts: changeArtifacts(artifact ? [{ ...artifact, id: 10, created_at: at("02") }, artifact] : []) }]);
    }
    if (endpoint.endsWith(`/git/commits/${runData.head_sha}`)) return json({ sha: runData.head_sha, tree: { sha: candidateTree }, parents: [] });
    if (endpoint.endsWith(`/git/commits/${synthetic}`)) return json({ sha: synthetic, tree: { sha: checkoutTree }, parents: [{ sha: tree }, { sha: mergeParent }] });
    if (endpoint.endsWith("/actions/artifacts/9/zip") && archive) return archive;
    throw new Error(`unexpected CI request: ${endpoint}`);
  };
}

function archiveFixture(control?: "failed" | "wrong-model" | "missing-row" | "direct-messages", checkout = revision) {
  const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
  const inventory = discoverGatewayInventory(root, join(repository, "ai-gateway"), deps, { lane: "inbound" }).rows;
  const builds = [`\tbuild\tvcs.revision=${checkout}`, "\tbuild\tvcs.modified=false"];
  const goBuilds = [...builds, ...new Set(inventory.filter(row => row.client.endsWith("-go")).map(row => {
    const module = row.client === "openai-go" ? "github.com/openai/openai-go/v3" : "github.com/anthropics/anthropic-sdk-go/v2";
    return `\tdep\t${module}\t${row.clientVersion}\th1:test`;
  }))];
  const directory = mkdtempSync(join(tmpdir(), "gateway-report-test-"));
  try {
    const prefix = "conformance-Test123";
    const bundle = join(directory, prefix);
    const zip = join(directory, "archive.zip");
    mkdirSync(bundle);
    const expectedRows = inventory.map(row => row.id);
    const rows = inventory.map((row, index) => {
      const fixture = join(root, "testdata/inbound", row.scenario);
      const messages = row.inboundAPI === "anthropic-messages";
      const expected = JSON.parse(readFileSync(join(fixture, messages ? "expected-inbound-messages.json" : "expected-inbound-chat.json"), "utf8"));
      const requests = parseRequestSnapshots(readFileSync(join(fixture, "recorded-requests.jsonl"), "utf8"));
      const mount = (turn: typeof expected.capture) => {
        turn.message.model = "public/conformance";
        if (!turn.events.length) turn.message.stopSequence = null;
        turn.requests[0].model = "messages";
        turn.requests[0].path = `/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-1${turn.requests[0].path}`;
      };
      if (messages && control !== "direct-messages") {
        for (const turn of Array.isArray(expected.capture) ? expected.capture : [expected.capture]) mount(turn);
      }
      const outcome = control === "failed" && index <= 1 ? (index === 0 ? "failed" : "not-executed") : "passed";
      const result = { ...identityOnly(row), selector: selector(row), invoked: outcome !== "not-executed", outcome,
        failedStage: outcome === "failed" ? "sdk-outcome" : outcome === "not-executed" ? "setup" : null,
        artifact: `inbound-${index}.json`, errors: outcome !== "passed" ? [log] : [] };
      if (control === "wrong-model" && index === 0) requests[0].body = { ...z.record(z.string(), z.unknown()).parse(requests[0].body), model: log };
      if (control !== "missing-row" || index !== 0) writeFileSync(join(bundle, result.artifact), json({ result, requests,
        requestCount: requests.length, capture: expected.capture, credentialMatched: true,
        credentialCheckResults: requests.map(() => true), hostLogs: log }));
      return result;
    });
    writeFileSync(join(bundle, "report.json"), json({ scope: "full-lane", filter: { lane: "inbound" }, candidate: { revision: checkout, checkoutStatus: "" },
      laneEvidence: { inbound: { pluginBuildInfo: builds, hostBuildInfo: builds, goDriverBuildInfo: goBuilds } }, expectedRows, rows, errors: [] }));
    execFileSync("zip", ["-qr", zip, prefix], { cwd: directory });
    return readFileSync(zip);
  } finally { rmSync(directory, { recursive: true, force: true }); }
}

function report(options?: Parameters<typeof apiFixture>[0]) {
  return generateReport(repository, attemptEvidence(7, 2, apiFixture(options)));
}

test("versioned output verifies this attempt, projects official recordings, and excludes diagnostic content", () => {
  const value = report({ archive: archiveFixture() });
  assert.equal(value.status, "passed", value.limitations.join(", "));
  assert.equal(value.artifact?.id, 9);
  assert.equal(value.verifiedAt, steps[0].completed_at);
  assert.equal(value.checkoutRevision, revision);
  assert.equal(value.expectedRows, value.rows.length);
  assert.ok(value.rows.length > 0);
  assert.ok(value.rows.every(row => row.status === "passed" && row.invoked && row.clientVersion && row.recording?.acquisitionSha256));
  assert.ok(value.rows.some(row => row.recording?.nativeCredentialRole === "api-key"));
  const text = markdown(value);
  assert.match(text, /attempt 2/);
  assert.match(text, /earlier official recording/);
  assert.ok(text.includes(value.rows[0].recording!.acquisitionSha256));
  assert.ok(text.includes(`${value.rows[0].recording!.acquisitionClient} ${value.rows[0].recording!.acquisitionVersion}`));
  assert.doesNotMatch(text + JSON.stringify(value), /javascript:|hostLogs|"body"|inbound-0\.json/);
  assert.deepEqual(z.toJSONSchema(reportSchema).properties?.schemaVersion, { type: "number", const: 1 });
});

test("selected attempt failure and absence are not refusal or green evidence", () => {
  const failure = report({ archive: archiveFixture("failed"), jobData: { ...job, conclusion: "failure", steps: [{ ...steps[0], conclusion: "failure" }, steps[1]] } });
  assert.equal(failure.status, "failed");
  assert.deepEqual(failure.rows.slice(0, 3).map(row => row.status), ["failed", "blocked", "evidence-unavailable"]);
  assert.equal(failure.rows[1].clientVersion, null);
  for (const [jobData, expected] of [
    [{ ...job, steps: [] }, "not-run"],
    [{ ...job, steps: [{ ...steps[0], conclusion: "skipped" }] }, "not-run"],
    [{ ...job, conclusion: "failure", steps: [] }, "blocked"],
    [{ ...job, steps }, "evidence-unavailable"],
  ] as const) {
    const value = report({ jobData: { ...jobData, steps: [...jobData.steps] } });
    assert.equal(value.status, expected);
    assert.equal(value.artifact, null);
    assert.equal(value.startedAt, run.run_started_at);
    if (value.stepConclusion === "skipped") assert.equal(value.verifiedAt, null);
    assert.match(markdown(value), /Report target: recorded replay/);
    assert.deepEqual(value.rows, []);
  }
});

test("missing witnesses, a contradictory model, and mismatched artifact provenance cannot establish a pass", () => {
  for (const control of ["missing-row", "wrong-model"] as const) {
    const value = report({ archive: archiveFixture(control) });
    assert.equal(value.status, "evidence-unavailable");
    assert.equal(value.rows[0].runnerOutcome, "passed");
    assert.equal(value.rows[0].status, "evidence-unavailable");
    assert.equal(value.rows[0].recording, null);
  }
  const direct = report({ archive: archiveFixture("direct-messages") });
  assert.equal(direct.status, "evidence-unavailable");
  assert.ok(direct.rows.some(row => row.api === "anthropic-messages" && row.runnerOutcome === "passed" && row.recording === null));
});

test("binds a PR checkout to the actual candidate and keeps the workflow result separate", () => {
  const archive = archiveFixture(undefined, "f".repeat(40));
  const runData = { ...run, event: "pull_request", conclusion: "failure" };
  const valid = report({ archive, runData });
  assert.equal(valid.status, "passed");
  assert.equal(valid.workflowConclusion, "failure");
  assert.match(markdown(valid), /started .*: \*\*failure\*\*/);
  assert.equal(report({ archive }).status, "evidence-unavailable", "push requires exact SHA");
  assert.equal(report({ archive, runData, checkoutTree: "0".repeat(40) }).status, "evidence-unavailable");
  assert.equal(report({ archive, runData, mergeParent: "0".repeat(40) }).status, "evidence-unavailable");
  assert.equal(report({ archive, changeArtifacts: items => [items[0]] }).artifact, null, "must not use the earlier attempt");
  assert.equal(report({ archive, changeArtifacts: items => [{ ...items[1], digest: `sha256:${"0".repeat(64)}` }] }).rows.length, 0);
  assert.deepEqual(report({ archive, changeArtifacts: items => [items[1], { ...items[1], id: 11 }] }).limitations, ["archive-attempt-mismatch"]);
  assert.deepEqual(report({ archive, changeArtifacts: items => [{ ...items[1], workflow_run: { id: 17, repository_id: 1315458055, head_sha: revision } }] }).limitations, ["archive-attempt-mismatch"]);
  assert.throws(() => report({ jobData: { ...job, run_attempt: 1 } }), /CI job mismatch/);
});

test("fixture provenance is compared to committed bytes even when Git status misses a modification", t => {
  const checkout = realpathSync(mkdtempSync(join(tmpdir(), "gateway-report-checkout-")));
  t.after(() => rmSync(checkout, { recursive: true, force: true }));
  for (const path of ["test/conformance/testdata/inbound", "test/conformance/tools/package.json", "ai-gateway/go.mod"]) {
    mkdirSync(dirname(join(checkout, path)), { recursive: true });
    cpSync(join(repository, path), join(checkout, path), { recursive: true });
  }
  const local = (...args: string[]) => execFileSync("git", args, { cwd: checkout, encoding: "utf8" }).trim();
  local("init", "--quiet");
  local("add", "--all");
  local("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "Fixture checkout");
  const candidate = local("rev-parse", "HEAD");
  const archive = archiveFixture(undefined, candidate);
  const api = apiFixture({ archive, candidateTree: local("rev-parse", "HEAD^{tree}"), runData: { ...run, head_sha: candidate }, jobData: { ...job, head_sha: candidate } });
  const project = () => generateReport(checkout, attemptEvidence(7, 2, api));
  assert.equal(project().status, "passed");
  const file = "test/conformance/testdata/inbound/openai-compatible/recorded/chat-text/recording.json";
  local("update-index", "--assume-unchanged", file);
  writeFileSync(join(checkout, file), "\n", { flag: "a" });
  assert.equal(local("status", "--porcelain"), "");
  const changed = project();
  assert.equal(changed.status, "evidence-unavailable");
  assert.ok(changed.limitations.includes("missing-or-invalid-row-evidence"));
});
