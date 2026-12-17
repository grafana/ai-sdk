import assert from "node:assert/strict";
import childProcess, { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { devNull, tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { test, type TestContext } from "node:test";
import { markdown, preview } from "./gateway-compatibility-preview.mts";
import { discoverGatewayInventory } from "./gateway-conformance.mts";
import { identityOnly, selector } from "./gateway-conformance-report.mts";
import { discoverMatrix } from "./gateway-matrix.mts";
import { replayInputFiles } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const repository = resolve(root, "../..");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const git = (...args: string[]) => execFileSync("git", args, {
  cwd: repository, encoding: "utf8",
  env: { PATH: process.env.PATH, SYSTEMROOT: process.env.SYSTEMROOT, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: devNull },
}).trim();
const revision = git("rev-parse", "HEAD");
const tree = git("rev-parse", "HEAD^{tree}");
const inventory = discoverGatewayInventory(root, join(repository, "ai-gateway"), deps, { lane: "inbound" }).rows;
const agentIDs = new Set(inventory.filter(row => row.lane === "inbound" && row.driver === "agent-http").map(row => row.id));
const sdkCount = inventory.length - agentIDs.size;
const build = [`\tbuild\tvcs.revision=${revision}`, "\tbuild\tvcs.modified=false"];
const encoded = (object: unknown) => Buffer.from(JSON.stringify(object));
const privateText = "[private](javascript:disallowed)";
const native = { method: "POST", path: "/v1/messages", headers: { authorization: privateText }, body: { text: privateText } };

function scenario(t: TestContext) {
  const directory = mkdtempSync(join(tmpdir(), "gateway-preview-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const fixture = {
    scope: "full-lane", filter: { lane: "inbound" } as Record<string, string>,
    candidate: { revision, checkoutStatus: "" },
    laneEvidence: { inbound: { pluginBuildInfo: [...build], hostBuildInfo: [...build], goDriverBuildInfo: [
      ...build, ...new Set(inventory.filter(row => row.client.endsWith("-go")).map(row => {
        const module = row.client === "openai-go" ? "github.com/openai/openai-go/v3" : "github.com/anthropics/anthropic-sdk-go/v2";
        return `\tdep\t${module}\t${row.clientVersion}\th1:fixture`;
      })),
    ] } },
    expectedRows: inventory.map(row => row.id), errors: [] as string[],
    rows: inventory.map((row, i) => ({ ...identityOnly(row), selector: selector(row), outcome: "passed", invoked: true,
      failedStage: null as string | null, errors: [] as string[], artifact: `inbound-${i}.json` })),
  };
  const provenance = { sourceRevision: revision, checkoutRevision: revision, checkoutTree: tree,
    runId: 1, jobId: 2, artifactId: 3, attempt: 1, verifiedAt: "2026-01-01T00:01:00Z", stepConclusion: "success" };
  const witness = (row: typeof fixture.rows[number]) => {
    if (agentIDs.has(row.id)) return encoded({ result: row, observation: privateText });
    const requestCount = replayInputFiles(join(root, "testdata", "inbound", row.scenario)).length;
    const turn = row.inboundAPI === "anthropic-messages" ? { completed: true, message: {}, events: [] } : { completed: true, choices: [{}] };
    return encoded({ result: row, requestCount, requests: Array.from({ length: requestCount }, () => native), hostLogs: privateText,
      capture: requestCount === 1 ? turn : Array.from({ length: requestCount }, () => turn),
      credentialMatched: true, credentialCheckResults: Array.from({ length: requestCount }, () => true) });
  };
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
  const { fixture, project, directory, witness } = scenario(t);
  const row = fixture.rows[0];
  const baseline = project();
  writeFileSync(join(directory, row.artifact), encoded({
    ...JSON.parse(witness(row).toString()),
    timings: { sdkChildMs: 3, replayTeardownMs: 1, hostTeardownMs: 20, comparisonMs: 0.1, clientMs: 4, totalMs: 26 },
  }));
  const result = project();
  assert.deepEqual(result, baseline);
  assert.equal(result.schemaVersion, 1);
  assert.equal(result.completePass, true);
  assert.equal(result.ci?.binding, "same-commit");
  assert.ok(result.counts.nativeRequests > sdkCount);
  assert.equal(result.agentRegressionCount, agentIDs.size);
  assert.equal(result.counts.passed, sdkCount);
  assert.equal(result.rows[0].clientVersion, fixture.rows[0].clientVersion);
  assert.equal(result.rows[0].evidence?.path, "./inbound-0.json");
  assert.match(markdown(result), /\[row\]\(\.\/inbound-0\.json\)/);
  assert.doesNotMatch(markdown(result) + JSON.stringify(result), /private|javascript:|hostLogs|"body"/);
  const unbound = preview(repository, join(directory, "report.json"), encoded(fixture));
  assert.equal(unbound.completePass, false);
  assert.equal(unbound.ci, null);
  assert.equal(unbound.reportedCheckoutRevision, revision);
});

test("agent-only and missing agent rows are not counted as SDK witnesses", t => {
  const { fixture, project } = scenario(t);
  const agent = fixture.rows.find(row => agentIDs.has(row.id));
  assert.ok(agent);
  const missing = project({ ...fixture, rows: fixture.rows.filter(row => row !== agent) });
  assert.equal(missing.reportedCount, sdkCount);
  assert.ok(missing.limitations.includes("row-reconciliation-errors"));
  const only = project({ ...fixture, scope: "filtered", filter: { id: agent.id }, expectedRows: [agent.id], rows: [agent] });
  assert.equal(only.reportedCount, 0);
  assert.equal(only.agentRegressionCount, 1);
  assert.ok(only.limitations.includes("no-sdk-witness-rows"));
  assert.ok(!only.limitations.includes("row-reconciliation-errors"));
  const sdk = fixture.rows.find(row => !agentIDs.has(row.id))!;
  const unexpected = project({ ...fixture, scope: "filtered", filter: { id: sdk.id }, expectedRows: [sdk.id], rows: [sdk, agent] });
  assert.equal(unexpected.reportedCount, 1);
  assert.ok(unexpected.limitations.includes("row-reconciliation-errors"));
});

test("preview distinguishes commit and tree attribution and rejects contradictory provenance", t => {
  const { fixture, project, witness, directory } = scenario(t);
  assert.ok(project(fixture, { reportSha256: "0".repeat(64) }).limitations.includes("provenance-unverified"));
  assert.ok(project(fixture, { checkoutTree: "0".repeat(40) }).limitations.includes("provenance-unverified"));
  assert.throws(() => project(fixture, { verifiedAt: "2026-01-01T01:00:00+01:00" }), /unsupported provenance/);
  const artificialCheckout = "0".repeat(39) + "1";
  assert.equal(project(fixture, { checkoutRevision: artificialCheckout }).ci, null);
  fixture.candidate.revision = tree;
  assert.equal(project(fixture, { checkoutRevision: tree }).ci, null);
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
    ["pin-unverified", ({ fixture }) => { fixture.laneEvidence.inbound.goDriverBuildInfo = [...build]; }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => { rmSync(join(directory, fixture.rows[0].artifact)); }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => {
      const row = fixture.rows[0];
      writeFileSync(join(directory, row.artifact), encoded({ result: row, requestCount: 0, requests: [] }));
    }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory }) => {
      const row = fixture.rows[0];
      writeFileSync(join(directory, row.artifact), encoded({ result: row, requestCount: 1, requests: [native] }));
    }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory, witness }) => {
      const row = fixture.rows[0];
      const data = JSON.parse(witness(row).toString());
      data.requests[0] = null;
      writeFileSync(join(directory, row.artifact), encoded(data));
    }],
    ["missing-or-invalid-row-evidence", ({ fixture, directory, witness }) => {
      const row = fixture.rows[0];
      const data = JSON.parse(witness(row).toString());
      data.requests[0].headers.authorization = null;
      writeFileSync(join(directory, row.artifact), encoded(data));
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

test("inbound Go compares only an unreplaced SDK build version", t => {
  const { fixture, project } = scenario(t);
  const row = fixture.rows.find(row => row.client === "openai-go")!;
  const info = fixture.laneEvidence.inbound.goDriverBuildInfo;
  const dependency = "\tdep\tgithub.com/openai/openai-go/v3\t";
  const index = info.findIndex(line => line.startsWith(dependency));
  assert.equal(project().completePass, true);
  for (const [pinMatched, ...lines] of [
    [null, `${dependency}${row.clientVersion}`, "\t=>\t../local\t(devel)"],
    [null, `${dependency}${row.clientVersion}`, "\t=>\tgithub.com/openai/openai-go/v3\tv3.0.0\th1:fixture"],
    [null, `${dependency}${row.clientVersion}`],
    [null, info[index], `${dependency}v3.0.0\th1:fixture`],
    [false, `${dependency}v3.0.0\th1:fixture`],
  ] satisfies [boolean | null, ...string[]][]) {
    fixture.laneEvidence.inbound.goDriverBuildInfo = [...info.slice(0, index), ...lines, ...info.slice(index + 1)];
    const result = project();
    assert.equal(result.completePass, false);
    assert.deepEqual(result.limitations, [pinMatched === null ? "pin-unverified" : "pin-mismatch"]);
    const actual = result.rows.find(result => result.id === row.id);
    assert.equal(actual?.pinMatched, pinMatched);
    assert.equal(actual?.clientVersion, null);
  }
});

test("a passing multi-turn row needs the fixture's full capture and native request counts", t => {
  const { fixture, directory, project, witness } = scenario(t);
  const row = fixture.rows.find(row => row.id.includes("/messages-dependent-tool-turns/"))!;
  const file = join(directory, row.artifact);
  const data = JSON.parse(witness(row).toString());
  assert.equal(data.capture.length, 3);
  data.capture.pop();
  writeFileSync(file, encoded(data));
  assert.ok(project().limitations.includes("missing-or-invalid-row-evidence"));
  data.requests.pop();
  data.requestCount--;
  writeFileSync(file, encoded(data));
  assert.ok(project().limitations.includes("missing-or-invalid-row-evidence"));
  data.capture = JSON.parse(witness(row).toString()).capture;
  data.credentialCheckResults.pop();
  writeFileSync(file, encoded(data));
  assert.ok(project().limitations.includes("missing-or-invalid-row-evidence"));
});

test("a passing inbound row needs one successful native credential check per request", async t => {
  const { fixture, directory, project, witness } = scenario(t);
  const row = fixture.rows.find(row => row.id.includes("/messages-dependent-tool-turns/"))!;
  for (const [name, changes] of Object.entries({
    "false aggregate and false result": { credentialMatched: false, credentialCheckResults: [true, false, true] },
    "missing aggregate": { credentialMatched: undefined },
    "false individual result": { credentialCheckResults: [true, false, true] },
    "short results": { credentialCheckResults: [true, true] },
    "missing results": { credentialCheckResults: undefined },
  })) {
    await t.test(name, () => {
      writeFileSync(join(directory, row.artifact), encoded({ ...JSON.parse(witness(row).toString()), ...changes }));
      const result = project();
      assert.equal(result.completePass, false);
      assert.ok(result.limitations.includes("missing-or-invalid-row-evidence"));
      assert.equal(result.counts.evidence, sdkCount - 1);
      assert.equal(result.rows.find(result => result.id === row.id)?.evidence, null);
      assert.doesNotMatch(markdown(result) + JSON.stringify(result), /credential(Matched|CheckResults)/);
    });
  }
});

test("preview preserves an invoked failure separately from uninvoked evidence", t => {
  const { fixture, directory, project, witness } = scenario(t);
  const row = fixture.rows[0];
  row.outcome = "failed";
  row.failedStage = "native-request";
  row.errors = [privateText];
  writeFileSync(join(directory, row.artifact), encoded({ ...JSON.parse(witness(row).toString()),
    credentialMatched: undefined, credentialCheckResults: undefined }));
  const result = project(fixture, { stepConclusion: "failure" });
  assert.equal(result.completePass, false);
  assert.equal(result.counts.failed, 1);
  assert.equal(result.counts.notExecuted, 0);
  assert.equal(result.counts.invoked, sdkCount);
  assert.equal(result.rows[0].failedStage, "native-request");
  assert.ok((result.rows[0].evidence?.nativeRequests ?? 0) >= 1);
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
  assert.ok(!projected.limitations.includes("row-reconciliation-errors"));
});

function wireScenario(t: TestContext) {
  const { directory, project } = scenario(t);
  const rows = discoverMatrix(root).rows.map((row, i) => ({ ...row, outcome: "passed", invoked: true,
    artifact: `row-${i}.json`, stage: "comparison", errors: [] }));
  for (const row of rows) {
    const requestCount = replayInputFiles(row.dir).length;
    writeFileSync(join(directory, row.artifact), encoded({
      result: row, requests: Array.from({ length: requestCount }, () => native), requestCount, capture: { chunks: [], usage: [] },
      route: { rowID: row.id, provider: row.provider },
    }));
  }
  const plugin = { sourceRevision: revision, revisionVerified: true, backendModules: build.join("\n") };
  const report = { scope: "full", filter: {}, metadata: { sourceRevision: revision, checkoutStatus: "", plugin,
    clientPackages: { "@ai-sdk/gateway": deps["@ai-sdk/gateway"] }, boots: [{ outcome: "ready" }] }, rows, errors: [] };
  return { directory, project, report };
}

test("Wire requires matching package build stamps and does not borrow an unbound Go pin", t => {
  const { directory, project, report } = wireScenario(t);
  const { plugin } = report.metadata;
  const baseline = project(report);
  assert.equal(baseline.completePass, true);
  const file = join(directory, report.rows[0].artifact);
  writeFileSync(file, encoded({
    ...JSON.parse(readFileSync(file, "utf8")),
    timings: { replayActivateMs: 15, sdkChildMs: 3, replayDeactivateMs: 10, comparisonMs: 4, dockerLogsMs: 12 },
  }));
  assert.deepEqual(project(report), baseline);
  for (const backendModules of [undefined, build[0], `${build[0]}\n\tbuild\tvcs.modified=true`,
    `\tbuild\tvcs.revision=${tree}\n${build[1]}`]) {
    const result = project({ ...report, metadata: { ...report.metadata, plugin: { ...plugin, backendModules } } });
    assert.ok(result.limitations.includes("build-revision-unverified"));
    assert.equal(result.completePass, false);
  }
  const result = project({ ...report, metadata: { ...report.metadata, plugin: {
    ...plugin, sourceRevision: "local-unverified: development build from an unverified working tree", revisionVerified: false,
  } } });
  assert.ok(result.limitations.includes("build-revision-unverified"));
  assert.doesNotMatch(markdown(result) + JSON.stringify(result), /development build/);
});

test("Wire distinguishes an unverified pin from contradictory version evidence", t => {
  const { directory, project, report } = wireScenario(t);
  const path = join(directory, "report.json");
  const unbound = preview(repository, path, encoded(report));
  assert.deepEqual(unbound.limitations, ["provenance-unverified", "pin-unverified"]);
  assert.equal(unbound.completePass, false);
  assert.equal(unbound.rows.find(row => row.client === "go")?.clientVersion, null);
  assert.equal(unbound.rows.find(row => row.client === "go")?.pinMatched, null);
  assert.equal(unbound.rows.find(row => row.client === "typescript")?.pinMatched, true);
  assert.match(markdown(unbound), / \| unverified \| providerwire-v4/);

  const missing = project({ ...report, metadata: { ...report.metadata, clientPackages: {} } });
  assert.deepEqual(missing.limitations, ["pin-unverified"]);
  assert.equal(missing.rows.find(row => row.client === "typescript")?.pinMatched, null);
  assert.equal(missing.completePass, false);

  const mismatch = project({ ...report, metadata: { ...report.metadata, clientPackages: { "@ai-sdk/gateway": "99.0.0" } } });
  assert.deepEqual(mismatch.limitations, ["pin-mismatch"]);
  assert.equal(mismatch.completePass, false);
  assert.equal(mismatch.rows.find(row => row.client === "typescript")?.pinMatched, false);
  assert.match(markdown(mismatch), / \| mismatch \| providerwire-v4/);
});

test("a passing Wire row needs a route for the same row and provider", async t => {
  const { directory, project, report } = wireScenario(t);
  const row = report.rows[0];
  const file = join(directory, row.artifact);
  const data = JSON.parse(readFileSync(file, "utf8"));
  for (const [name, route] of Object.entries({
    "different route row": { ...data.route, rowID: "other-row" },
    "different route provider": { ...data.route, provider: "other-provider" },
    "missing route": undefined,
  })) {
    await t.test(name, () => {
      writeFileSync(file, encoded({ ...data, route }));
      const result = project(report);
      assert.equal(result.completePass, false);
      assert.ok(result.limitations.includes("missing-or-invalid-row-evidence"));
      assert.equal(result.counts.evidence, report.rows.length - 1);
      assert.equal(result.rows.find(result => result.id === `providerwire/${row.id}`)?.evidence, null);
      assert.doesNotMatch(markdown(result) + JSON.stringify(result), /other-row|other-provider/);
    });
  }
});

test("package preview CLI resolves caller-relative paths and sanitizes parse failures", t => {
  const { directory, fixture } = scenario(t);
  const path = join(directory, "report with spaces.json");
  writeFileSync(path, encoded(fixture));
  const args = ["--filter", "@ai-sdk/conformance-tools", "gateway:compatibility-preview", "--report", relative(repository, path)];
  const run = (...extra: string[]) => spawnSync("pnpm", [...args, ...extra], { cwd: repository, encoding: "utf8" });
  const md = run();
  assert.equal(md.status, 0);
  assert.match(md.stdout, /^# Gateway compatibility evidence preview/);
  assert.equal(JSON.parse(run("--format", "json").stdout).schemaVersion, 1);
  writeFileSync(path, privateText);
  const failure = run();
  assert.notEqual(failure.status, 0);
  assert.equal(failure.stdout, "");
  assert.match(failure.stderr, /Cannot preview evidence/);
  assert.doesNotMatch(failure.stderr, /javascript:|\[private\]/);
});

test("preview Git checks ignore the caller's unrelated repository, index, objects, and config", t => {
  const { directory, project } = scenario(t);
  const unrelated = join(directory, "unrelated");
  mkdirSync(unrelated);
  git("init", "--quiet", unrelated);
  const gitDir = join(unrelated, ".git");
  const overrides = { GIT_DIR: gitDir, GIT_WORK_TREE: unrelated, GIT_COMMON_DIR: gitDir,
    GIT_INDEX_FILE: join(gitDir, "index"), GIT_OBJECT_DIRECTORY: join(gitDir, "objects"), GIT_CONFIG_COUNT: "1",
    GIT_CONFIG_KEY_0: "core.worktree", GIT_CONFIG_VALUE_0: unrelated };
  const saved = Object.fromEntries(Object.keys(overrides).map(key => [key, process.env[key]]));
  const realSpawn = childProcess.spawnSync;
  const calls: Parameters<typeof realSpawn>[] = [];
  t.mock.method(childProcess, "spawnSync", (...args: Parameters<typeof realSpawn>) => {
    calls.push(args);
    return realSpawn(...args);
  });
  syncBuiltinESMExports();
  Object.assign(process.env, overrides);
  try {
    const output = project();
    assert.ok(calls.length > 1);
    for (const [index, [file, args, options]] of calls.entries()) {
      assert.equal(file, "git");
      assert.equal(options?.cwd, realpathSync(repository));
      const env = options?.env ?? process.env;
      if (index === 0) {
        assert.deepEqual(args, ["--no-replace-objects", "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel"]);
        assert.deepEqual(Object.keys(env).sort(), ["GIT_ALLOW_PROTOCOL", "GIT_NO_LAZY_FETCH", "GIT_OPTIONAL_LOCKS",
          "GIT_TERMINAL_PROMPT", "HOME", "PATH", "SYSTEMROOT", "XDG_CONFIG_HOME"].sort());
        assert.equal(env.HOME, process.env.HOME);
        assert.equal(env.XDG_CONFIG_HOME, process.env.XDG_CONFIG_HOME);
      } else {
        assert.deepEqual(args?.slice(0, 5), ["--git-dir=.git", "--work-tree=.", "--no-replace-objects", "-c", "core.fsmonitor=false"]);
        assert.deepEqual(Object.keys(env).sort(), ["GIT_ALLOW_PROTOCOL", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM",
          "GIT_NO_LAZY_FETCH", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT", "PATH", "SYSTEMROOT"]);
      }
      assert.equal(env.GIT_NO_LAZY_FETCH, "1");
      assert.equal(env.GIT_ALLOW_PROTOCOL, "");
      assert.equal(env.GIT_OPTIONAL_LOCKS, "0");
    }
    assert.equal(output.completePass, true);
    assert.equal(output.ci?.binding, "same-commit");
    assert.equal(output.ci?.sourceRevision, revision);
  } finally {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    t.mock.restoreAll();
    syncBuiltinESMExports();
  }
});

test("checkout discovery accepts a normal checkout through its physical path", t => {
  const { directory, report } = wireScenario(t);
  const [row] = report.rows;
  const checkout = join(directory, process.platform === "win32" ? "standalone" : "standalone ");
  const alias = join(directory, "checkout-link");
  for (const file of [relative(repository, row.dir), "test/conformance/go.mod", "test/conformance/tools/package.json"]) {
    const target = join(checkout, file);
    mkdirSync(resolve(target, ".."), { recursive: true });
    cpSync(join(repository, file), target, { recursive: true });
  }
  git("init", "--quiet", "--initial-branch=preview-test", checkout);
  git("-C", checkout, "add", "--all");
  git("-C", checkout, "-c", "user.name=Preview test", "-c", "user.email=preview@example.invalid", "-c", "commit.gpgsign=false",
    "-c", `core.hooksPath=${join(directory, "no-hooks")}`, "commit", "--quiet", "-m", "Preview fixture");
  symlinkSync(checkout, alias, "dir");
  const selection = { ...report, scope: "filtered", filter: { scenario: row.name, client: row.client }, rows: [row] };
  const result = preview(alias, join(directory, "report.json"), encoded(selection));
  assert.equal(result.scope, "filtered");
  assert.equal(result.counts.evidence, 1);
  assert.equal(result.rows[0].id, `providerwire/${row.id}`);
});

test("checkout discovery rejects an unexpected root or trust failure before evidence reads", async t => {
  for (const [name, response] of Object.entries({
    "unexpected root": { status: 0, stderr: "" },
    "whitespace-distinct root": { status: 0, stdout: `${realpathSync(repository)} \n`, stderr: "" },
    "trust rejected": { status: 128, stderr: "fatal: detected dubious ownership" },
  })) {
    await t.test(name, t => {
      const { directory, project } = scenario(t);
      let calls = 0;
      t.mock.method(childProcess, "spawnSync", () => {
        calls++;
        return { stdout: `${directory}\n`, ...response };
      });
      syncBuiltinESMExports();
      try {
        assert.throws(() => project(), { message: "Cannot preview evidence: Git could not verify the intended checkout." });
        assert.equal(calls, 1);
      } finally {
        t.mock.restoreAll();
        syncBuiltinESMExports();
      }
    });
  }
});

test("preview omits foreign identities and rejects Markdown labels from unsupported report shapes", t => {
  const { fixture, project } = scenario(t);
  fixture.rows[0].nativeBackend = privateText;
  const result = project();
  assert.ok(result.limitations.includes("row-reconciliation-errors"));
  assert.doesNotMatch(markdown(result) + JSON.stringify(result), /private|javascript:/);
  assert.throws(() => project({ ...fixture, scope: "full-gateway" }), /expected one recorded inbound/);
});
