import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test, type TestContext } from "node:test";
import { markdown, preview } from "./gateway-compatibility-preview.mts";
import { discoverGatewayInventory } from "./gateway-conformance.mts";
import { identityOnly, selector } from "./gateway-conformance-report.mts";
import { discoverMatrix } from "./gateway-matrix.mts";

const root = resolve(import.meta.dirname, "..");
const repository = resolve(root, "../..");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const git = (...args: string[]) => execFileSync("git", args, { cwd: repository, encoding: "utf8" }).trim();
const revision = git("rev-parse", "HEAD");
const tree = git("rev-parse", "HEAD^{tree}");
const inventory = discoverGatewayInventory(root, join(repository, "ai-gateway"), deps, { lane: "inbound" }).rows;
const build = [`\tbuild\tvcs.revision=${revision}`, "\tbuild\tvcs.modified=false"];
const encoded = (object: unknown) => Buffer.from(JSON.stringify(object));
const privateText = "[private](javascript:disallowed)";

function scenario(t: TestContext) {
  const directory = mkdtempSync(join(tmpdir(), "gateway-preview-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const fixture = {
    scope: "full-lane", filter: { lane: "inbound" } as Record<string, string>,
    candidate: { revision, checkoutStatus: "" },
    laneEvidence: { inbound: { pluginBuildInfo: [...build], hostBuildInfo: [...build], goDriverBuildInfo: [
      ...build, ...inventory.filter(row => row.client.endsWith("-go")).map(row => {
        const module = row.client === "openai-go" ? "github.com/openai/openai-go/v3" : "github.com/anthropics/anthropic-sdk-go/v2";
        return `\tdep\t${module}\t${row.clientVersion}\tunused-checksum`;
      }),
    ] } },
    expectedRows: inventory.map(row => row.id), errors: [] as string[],
    rows: inventory.map((row, i) => ({ ...identityOnly(row), selector: selector(row), outcome: "passed", invoked: true,
      failedStage: null as string | null, errors: [] as string[], artifact: `inbound-${i}.json` })),
  };
  const provenance = { sourceRevision: revision, checkoutRevision: revision, checkoutTree: tree,
    runId: 1, jobId: 2, artifactId: 3, attempt: 1, verifiedAt: "2026-01-01T00:01:00Z", stepConclusion: "success" };
  const witness = (row: typeof fixture.rows[number]) => encoded({ result: row, requestCount: 1, requests: [{ body: privateText }], hostLogs: privateText });
  for (const row of fixture.rows) writeFileSync(join(directory, row.artifact), witness(row));
  const project = (report: unknown = fixture, options: Partial<typeof provenance> & { reportSha256?: string } = {}) => {
    const bytes = encoded(report);
    return preview(repository, join(directory, "report.json"), bytes, encoded({
      ...provenance, reportSha256: createHash("sha256").update(bytes).digest("hex"), ...options,
    }));
  };
  return { directory, fixture, project, provenance, witness };
}

test("preview binds a full inbound attempt to the source and sibling evidence without exposing raw content", t => {
  const { fixture, project, directory } = scenario(t);
  const result = project();
  assert.equal(result.schemaVersion, 1);
  assert.equal(result.completePass, true);
  assert.equal(result.ci?.binding, "same-commit");
  assert.equal(result.counts.nativeRequests, fixture.rows.length);
  assert.equal(result.rows[0].clientVersion, fixture.rows[0].clientVersion);
  assert.equal(result.rows[0].evidence?.path, "./inbound-0.json");
  assert.match(markdown(result), /\[row\]\(\.\/inbound-0\.json\)/);
  assert.doesNotMatch(markdown(result) + JSON.stringify(result), /private|javascript:|hostLogs|"body"/);
  const unbound = preview(repository, join(directory, "report.json"), encoded(fixture));
  assert.equal(unbound.completePass, false);
  assert.equal(unbound.ci, null);
  assert.equal(unbound.reportedCheckoutRevision, revision);
});

test("preview distinguishes commit and tree attribution and rejects contradictory provenance", t => {
  const { fixture, project, witness, directory } = scenario(t);
  assert.ok(project(fixture, { reportSha256: "0".repeat(64) }).limitations.includes("provenance-unverified"));
  assert.ok(project(fixture, { checkoutTree: "0".repeat(40) }).limitations.includes("provenance-unverified"));
  assert.throws(() => project(fixture, { verifiedAt: "2026-01-01T01:00:00+01:00" }), /unsupported provenance/);
  const artificialCheckout = "0".repeat(39) + "1";
  assert.equal(project(fixture, { checkoutRevision: artificialCheckout }).ci, null);
  fixture.candidate.revision = artificialCheckout;
  for (const key of ["hostBuildInfo", "pluginBuildInfo", "goDriverBuildInfo"] as const) {
    fixture.laneEvidence.inbound[key][0] = `\tbuild\tvcs.revision=${artificialCheckout}`;
  }
  const result = project(fixture, { checkoutRevision: artificialCheckout });
  assert.equal(result.ci?.binding, "caller-supplied-tree");
  assert.equal(result.completePass, true);
  fixture.rows[0].artifact = "inbound-9999.json";
  writeFileSync(join(directory, fixture.rows[0].artifact), witness(fixture.rows[0]));
  assert.equal(project(fixture, { checkoutRevision: artificialCheckout, stepConclusion: "failure" }).completePass, false);
});

test("preview refuses to upgrade filtered, dirty, partial, duplicate or uninvoked evidence into a full pass", async t => {
  for (const [reason, mutate] of [
    ["checkout-not-verified-clean", ({ fixture }) => { fixture.candidate.checkoutStatus = privateText; }],
    ["runner-errors", ({ fixture }) => { fixture.errors.push(privateText); }],
    ["build-revision-unverified", ({ fixture }) => { fixture.laneEvidence.inbound.pluginBuildInfo[1] = "\tbuild\tvcs.modified=true"; }],
    ["row-reconciliation-errors", ({ fixture }) => { fixture.rows.pop(); }],
    ["row-reconciliation-errors", ({ fixture }) => { fixture.rows.push(fixture.rows[0]); }],
    ["row-reconciliation-errors", ({ fixture }) => { fixture.expectedRows = fixture.expectedRows.slice(0, -1); }],
    ["row-reconciliation-errors", ({ fixture }) => { fixture.rows[0].invoked = false; }],
    ["pin-mismatch", ({ fixture }) => { fixture.rows[0].clientVersion = "9.9.9"; }],
    ["pin-mismatch", ({ fixture }) => { fixture.laneEvidence.inbound.goDriverBuildInfo = [...build]; }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => { rmSync(join(directory, fixture.rows[0].artifact)); }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => {
      const row = fixture.rows[0];
      writeFileSync(join(directory, row.artifact), encoded({ result: row, requestCount: 0, requests: [] }));
    }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => {
      const path = join(directory, fixture.rows[0].artifact);
      rmSync(path);
      symlinkSync(fixture.rows[1].artifact, path);
    }],
    ["missing-or-invalid-row-evidence", ({ fixture }) => { fixture.rows[0].artifact = "../inbound-0.json"; }],
    ["missing-or-invalid-row-evidence", ({ fixture }) => { fixture.rows[0].artifact = "javascript:disallowed"; }],
    ["missing-or-invalid-row-evidence", ({ fixture }) => { fixture.rows[0].artifact = fixture.rows[1].artifact; }],
    ["filtered-selection", ({ fixture }) => {
      fixture.scope = "filtered";
      fixture.filter = { id: fixture.rows[0].id };
      fixture.rows = fixture.rows.slice(0, 1);
      fixture.expectedRows = [fixture.rows[0].id];
    }],
  ] satisfies [string, (input: ReturnType<typeof scenario>) => void][]) {
    await t.test(reason, t => {
      const sample = scenario(t);
      mutate(sample);
      const result = sample.project();
      assert.equal(result.completePass, false);
      assert.ok(result.limitations.includes(reason));
      assert.doesNotMatch(markdown(result) + JSON.stringify(result), /private|javascript:|\.\.\//);
    });
  }
});

test("preview preserves an invoked failure separately from uninvoked evidence", t => {
  const { fixture, directory, project, witness } = scenario(t);
  const row = fixture.rows[0];
  row.outcome = "failed";
  row.failedStage = "native-request";
  row.errors = [privateText];
  writeFileSync(join(directory, row.artifact), witness(row));
  const result = project(fixture, { stepConclusion: "failure" });
  assert.equal(result.completePass, false);
  assert.equal(result.counts.failed, 1);
  assert.equal(result.counts.notExecuted, 0);
  assert.equal(result.counts.invoked, fixture.rows.length);
  assert.equal(result.rows[0].failedStage, "native-request");
  assert.equal(result.rows[0].evidence?.nativeRequests, 1);
  assert.doesNotMatch(markdown(result), /private|javascript:|refused/);
});

test("preview preserves failed and not-executed Wire facts without treating them as refusals", t => {
  const { directory, project } = scenario(t);
  const { rows } = discoverMatrix(root);
  const [row] = rows;
  const artifact = "row-0.json";
  const failed = { ...row, stage: "provider-setup", invoked: false, outcome: "failed", errors: [privateText], artifact };
  const blocked = { ...rows[1], stage: "harness", invoked: false, outcome: "not-executed", errors: [privateText] };
  writeFileSync(join(directory, artifact), encoded({ result: failed, requestCount: 0, requests: [] }));
  const projected = project({ scope: "filtered", filter: { scenario: row.name, "plugin-dir": privateText },
    metadata: { sourceRevision: revision, checkoutStatus: "", clientPackages: { "@ai-sdk/gateway": deps["@ai-sdk/gateway"] }, boots: [{ outcome: "failed" }] },
    rows: [failed, blocked], errors: [privateText] }, { stepConclusion: "failure" });
  assert.equal(projected.completePass, false);
  assert.equal(projected.counts.failed, 1);
  assert.equal(projected.counts.notExecuted, 1);
  assert.equal(projected.counts.invoked, 0);
  assert.equal(projected.rows[0].evidence?.nativeRequests, 0);
  assert.equal(projected.rows[1].evidence, null);
  assert.doesNotMatch(markdown(projected) + JSON.stringify(projected), /private|javascript:|refused|"dir"/);
});

test("preview omits foreign identities and rejects Markdown labels from unsupported report shapes", t => {
  const { fixture, project } = scenario(t);
  fixture.rows[0].nativeBackend = privateText;
  const result = project();
  assert.ok(result.limitations.includes("row-reconciliation-errors"));
  assert.doesNotMatch(markdown(result) + JSON.stringify(result), /private|javascript:/);
  assert.throws(() => project({ ...fixture, scope: "full-gateway" }), /expected one recorded inbound/);
});
