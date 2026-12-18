import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { parseAllDocuments, parseDocument } from "yaml";

const root = resolve(import.meta.dirname, "../../..");
const document = parseDocument(readFileSync(resolve(root, ".github/workflows/ci.yml"), "utf8"));
assert.deepEqual(document.errors, []);
const workflow = document.toJS() as { concurrency: { group: string; "cancel-in-progress": string }; on: { push: { branches: string[]; tags?: string[] }; pull_request: unknown; merge_group: unknown }; jobs: Record<string, { name?: string; if?: string; needs?: string | string[]; permissions?: Record<string, string>; concurrency?: unknown; strategy?: { "fail-fast"?: boolean; matrix?: unknown }; outputs?: Record<string, string>; uses?: string; with?: Record<string, unknown>; "continue-on-error"?: boolean; steps?: Array<{ name?: string; id?: string; shell?: string; if?: string; run?: string; uses?: string; env?: Record<string, string>; with?: Record<string, unknown>; "continue-on-error"?: boolean; "timeout-minutes"?: number }> }> };
const jobs = workflow.jobs;
const source = ["ci", "race", "docs-lint", "module-resolution", "parity-baseline", "integration-test", "conformance-test"];
const sourceGuard = "github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true'";
const pushGuard = "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'grafana/ai-sdk' }}";
const sourceGuard = "github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true'";
const pluginWorkers = ["changes", "gateway-build", "plugin-frontend", "plugin-e2e", "plugin-host"];
const normalize = (value: string | undefined) => value?.replace(/\s+/g, " ").trim();
const needs = (job: string) => [jobs[job]!.needs ?? []].flat();
const steps = (job: string) => jobs[job]!.steps ?? [];
const commands = (job: string) => steps(job).map((step) => step.run ?? "").join("\n");
const dependencies = (job: string) => {
  const seen = new Set<string>();
  const pending = [...needs(job)];
  while (pending.length > 0) {
    const dependency = pending.pop()!;
    assert.ok(jobs[dependency], `missing dependency ${dependency}`);
    if (seen.has(dependency)) continue;
    seen.add(dependency);
    pending.push(...needs(dependency));
  }
  return seen;
};

describe("candidate-source workflow gates", () => {
  it("keeps pnpm packages under the shared lockfile root", () => {
    const workspace = parseDocument(readFileSync(resolve(root, "pnpm-workspace.yaml"), "utf8")).toJS() as { packages: string[] };
    const lockfile = parseAllDocuments(readFileSync(resolve(root, "pnpm-lock.yaml"), "utf8")).at(-1)?.toJS() as { importers: Record<string, unknown> };
    for (const packagePath of workspace.packages) {
      assert.equal(relative(root, resolve(root, packagePath)), packagePath);
      assert.ok(Object.hasOwn(lockfile.importers, packagePath), `${packagePath} missing from root lockfile`);
    }
  });

  it("keeps candidate-source checks blocking without standalone prerequisites", () => {
    for (const job of source) {
      assert.ok(jobs[job], `missing source check ${job}`);
      assert.equal(jobs[job]!.if, ["ci", "conformance-test", "race"].includes(job) ? "${{ always() }}" : job === "docs-lint" ? undefined : "${{ !cancelled() }}", `${job} must run on PR and push`);
      const required = dependencies(job);
      assert.ok(!required.has("plugin-validation"), `${job} depends on the artifact gate`);
      for (const path of [job, ...required]) {
        assert.doesNotMatch(commands(path), /test-candidate-source|test-go-client-standalone/);
      }
    }
    for (const task of ["test-module-policy", "test-ci-workflow", "verify-ai-gateway-boundary", "verify-module-requirements", "verify-sdk-gateway-isolation"]) {
      assert.match(commands("module-resolution"), new RegExp(`mise run ${task}`));
    }
    assert.match(commands("parity-baseline"), /test-providerwire-v4/);
    assert.match(commands("direct-conformance-test"), /test-conformance/);
    assert.match(commands("integration-test"), /test-integration/);
    for (const task of ["fmt-check", "release-check", "vet", "build", "test-short"]) {
      assert.match(commands("build-test"), new RegExp(`mise run ${task}\\b`));
    }
    assert.match(commands("lint"), /mise run lint/);
  });

  it("requires the complete race matrix unless a PR is confidently docs-only", () => {
    assert.deepEqual(needs("race"), ["changes", "race-shard"]);
    assert.deepEqual(needs("race-shard"), ["changes"]);
    assert.equal(jobs["race-shard"]!.if, `\${{ !cancelled() && (${sourceGuard}) }}`);
    const [docs, gate] = steps("race");
    assert.equal(docs?.if, "${{ github.event_name == 'pull_request' && needs.changes.result == 'success' && needs.changes.outputs.docs_only == 'true' && needs.race-shard.result == 'skipped' }}");
    assert.equal(gate?.if, `\${{ ${sourceGuard} || needs.race-shard.result != 'skipped' }}`);
    assert.deepEqual(gate?.env, { RACE_RESULT: "${{ needs.race-shard.result }}" });
    for (const job of ["race", "race-shard"]) {
      assert.notEqual(jobs[job]!["continue-on-error"], true);
      assert.ok(steps(job).every(step => step["continue-on-error"] !== true));
    }
    for (const result of ["success", "failure", "cancelled", "skipped"]) {
      const run = spawnSync("bash", ["-c", gate!.run!], { env: { ...process.env, RACE_RESULT: result } });
      assert.equal(run.status === 0, result === "success", result);
    }
  });

  it("assigns every short race package to exactly one matrix entry", () => {
    const strategy = jobs["race-shard"]!.strategy!;
    assert.deepEqual(strategy, {
      "fail-fast": false,
      matrix: { shard: ["sdk", "gateway-pkg", "gateway-other", "contracts"] },
    });
    const check = steps("race-shard").find(step => step.run === "mise run test-race -- --check")!;
    const run = steps("race-shard").find(step => step.run === 'mise run test-race -- "$RACE_SHARD"')!;
    assert.equal(check.if, "${{ matrix.shard == 'gateway-pkg' }}");
    assert.equal(run.if, undefined);
    assert.deepEqual(run.env, { GOFLAGS: "-tags=ci_separate_chat_completions_contract", RACE_SHARD: "${{ matrix.shard }}" });
    assert.deepEqual(check.env, { GOFLAGS: run.env.GOFLAGS });
    const verify = (entries: string[]) => spawnSync("bash", ["-c", check.run! + ' "$@"', "check", ...entries], {
      cwd: root, env: { ...process.env, ...check.env }, encoding: "utf8",
    });
    const valid = verify((strategy.matrix as { shard: string[] }).shard);
    assert.equal(valid.status, 0, valid.stderr);
    const invalid = verify(["sdk", "gateway-other", "gateway-other", "contracts"]);
    assert.notEqual(invalid.status, 0, invalid.stderr);
    assert.match(invalid.stderr, /no shard: .*\/ai-gateway\/pkg/);
    assert.match(invalid.stderr, /assigned 2 times: .*\/ai-gateway\/providerwire\/v4/);
  });

  it("requires the installed-package provider shape check in the parity job", () => {
    const shape = steps("parity-baseline").find((step) => step.run === "mise run parity-provider-shape");
    assert.ok(shape);
    assert.equal(shape.if, "${{ github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true' }}");
    assert.notEqual(shape["continue-on-error"], true);
    assert.equal(shape.env?.AI_SDK_UPSTREAM_ROOT, undefined);
  });

  it("keeps command coverage required and repeats it only for retained plugin packages", () => {
    const integration = steps("integration-test").find((step) => step.run === "mise run test-integration");
    assert.ok(integration);
    assert.equal(integration.if, "${{ github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true' }}");
    assert.notEqual(integration["continue-on-error"], true);
    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    const task = mise.split("[tasks.test-integration]")[1]!.split(/\n\[/)[0]!;
    assert.match(task, /mise run test-ai-gateway-command/);
    const host = "plugin-host";
    assert.deepEqual(needs(host), ["gateway-build-test"]);
    assert.equal(normalize(jobs[host]!.if), pushGuard.replace("${{ ", "${{ !cancelled() && "));
    for (const job of ["plugin-e2e", "plugin-frontend"]) {
      assert.ok(!dependencies(job).has("gateway-build-test"), job);
    }
    const hostSteps = steps(host);
    const restore = hostSteps.find(step => step.id === "test-build")!;
    const command = hostSteps.find(step => step.name === "Plugin test host suites")!;
    assert.ok(hostSteps.indexOf(restore) >= 0 && hostSteps.indexOf(restore) < hostSteps.indexOf(command));
    assert.equal(restore.if,
      "${{ needs.gateway-build-test.result == 'success' && needs.gateway-build-test.outputs.command-ready == 'true' && needs.gateway-build-test.outputs.client-ready == 'true' }}");
    assert.notEqual(restore["continue-on-error"], true);
    assert.equal(command.if, undefined, "run when the optional helper restore was skipped, but not when verification failed");
    assert.deepEqual(command.env, { AI_GATEWAY_CI_TEST_DIR: "${{ steps.test-build.outputs.directory }}" });
    assert.notEqual(command["continue-on-error"], true);
    assert.deepEqual(Object.keys(jobs).filter(job => commands(job).includes("mise run test-ai-gateway-command")), [host]);
  });

  it("runs the complete browser suite across verified package consumers and keeps failed reports separately", () => {
    const job = "plugin-e2e";
    assert.deepEqual(needs(job), ["changes", "gateway-build"]);
    assert.equal(jobs[job]!.if, "${{ !cancelled() && needs.gateway-build.result == 'success' && (" + sourceGuard + ") }}");
    assert.equal(jobs[job]!.strategy?.["fail-fast"], false);
    const { shard } = jobs[job]!.strategy?.matrix as { shard: Array<number | string> };
    assert.deepEqual(shard, [1, 2, 3, "middleware"]);
    const jobSteps = steps(job);
    const restore = jobSteps.find(step => step.name === "Restore the candidate plugin package")!;
    assert.deepEqual(restore.env, { PACKAGE_DIR: "${{ steps.package-build.outputs.directory }}" });
    assert.equal(restore.run, 'cp -a "$PACKAGE_DIR/plugin" ai-gateway/dist');
    const e2e = jobSteps.find(step => step.name === "Plugin end-to-end tests")!;
    assert.ok(jobSteps.indexOf(e2e) > jobSteps.indexOf(restore));
    assert.equal(e2e.env?.SHARD, "${{ matrix.shard }}");
    assert.equal(e2e.env?.GRAFANA_VERSION, undefined, "use the Grafana image pinned in docker-compose.yaml");
    assert.match(readFileSync(resolve(root, "ai-gateway/docker-compose.yaml"), "utf8"), /grafana_version: \$\{GRAFANA_VERSION:-nightly@sha256:[0-9a-f]{64}\}/);
    assert.ok((e2e["timeout-minutes"] ?? 0) > 0);
    const task = readFileSync(resolve(root, "mise.toml"), "utf8").split("[tasks.test-ai-gateway-e2e]")[1]!.split(/\n\[/)[0]!;
    assert.ok(task.includes('bash ai-gateway/scripts/e2e.sh "$@"'));
    const script = readFileSync(resolve(root, "ai-gateway/scripts/e2e.sh"), "utf8");
    assert.ok(script.includes('pnpm e2e "$@"'));
    assert.doesNotMatch(script, /--with-deps/);
    for (const lane of shard) {
      const attempt = spawnSync("bash", ["-ec", 'mise() { printf "%s\\n" "$@"; }\n' + e2e.run], {
        env: { ...process.env, SHARD: String(lane) }, encoding: "utf8",
      });
      assert.equal(attempt.status, 0, attempt.stderr);
      assert.deepEqual(attempt.stdout.trimEnd().split("\n"), ["run", "test-ai-gateway-e2e", "--", ...(lane === "middleware"
        ? ["--grep", "@middleware-lifecycle"]
        : ["--grep-invert", "@middleware-lifecycle", "--shard", `${lane}/3`])]);
    }
    const [browsers, seed] = jobSteps.filter(step => step.with?.path === "~/.cache/ms-playwright");
    assert.match(browsers!.uses!, /^actions\/cache\/restore@[0-9a-f]{40}$/);
    assert.equal(browsers!.with?.key, "${{ runner.os }}-${{ runner.arch }}-playwright-${{ steps.playwright.outputs.version }}");
    assert.equal(browsers!.with?.["restore-keys"], undefined);
    assert.match(seed!.uses!, /^actions\/cache\/save@[0-9a-f]{40}$/);
    assert.equal(seed!.if, pushGuard.replace(" }}", " && matrix.shard == 1 && steps.playwright-cache.outputs.cache-hit != 'true' }}"));
    assert.equal(seed!.with?.key, "${{ steps.playwright-cache.outputs.cache-primary-key }}");
    assert.ok(jobSteps.indexOf(browsers!) < jobSteps.indexOf(e2e) && jobSteps.indexOf(e2e) < jobSteps.indexOf(seed!));
    const report = jobSteps.at(-1)!;
    assert.equal(report.if, "${{ failure() }}");
    assert.match(report.uses!, /^actions\/upload-artifact@[0-9a-f]{40}$/);
    assert.deepEqual(report.with, {
      name: "grafana-aigateway-app-playwright-report-${{ github.sha }}-${{ github.run_attempt }}-${{ matrix.shard }}",
      path: "ai-gateway/playwright-report", "if-no-files-found": "ignore",
    });
  });

  it("builds once, validates the verified package, and keeps it only for eligible pushes", () => {
    const job = "plugin-build";
    assert.equal(jobs[job]!.name, "Build and test AI Gateway plugin");
    assert.deepEqual(needs(job), pluginWorkers);
    assert.equal(jobs[job]!.if, "${{ !cancelled() }}");
    assert.deepEqual(needs("gateway-build"), ["changes"]);
    assert.deepEqual(needs("plugin-frontend"), ["changes"]);
    for (const replay of ["gateway-conformance-shard", "conformance-test", "gateway-conformance-test"]) {
      assert.ok(!dependencies("plugin-validation").has(replay), replay);
    }
    assert.match(commands("gateway-build"), /bash scripts\/build-gateway-ci-bundle\.sh/);
    for (const consumer of [job, "plugin-host", "plugin-e2e"]) {
      assert.doesNotMatch(commands(consumer), /build-ai-gateway-plugin/);
    }
    const producer = readFileSync(resolve(root, "scripts/build-gateway-ci-bundle.sh"), "utf8");
    assert.match(producer, /git rev-parse HEAD.*GITHUB_SHA/);
    assert.match(producer, /git status --porcelain --untracked-files=all/);
    assert.equal((producer.match(/mise run build-ai-gateway-plugin/g) ?? []).length, 1);
    assert.match(commands("plugin-frontend"), /bash ai-gateway\/scripts\/verify-generated-manifest\.sh/);
    assert.match(commands("plugin-frontend"), /git status --porcelain --untracked-files=all -- ai-gateway\)"/);
    assert.match(commands("plugin-frontend"), /mise run test-ai-gateway-frontend/);
    for (const owner of [job, "gateway-build", "plugin-frontend", "plugin-e2e", "plugin-host"]) {
      const checkout = steps(owner).find(step => step.uses?.startsWith("actions/checkout@"));
      assert.ok(checkout?.with?.["persist-credentials"] === false && checkout.with.ref === undefined);
    }
    const jobSteps = steps(job);
    assert.ok(jobSteps.every(step => step["continue-on-error"] !== true));
    const order = [
      jobSteps.findIndex(step => step.uses === "./.github/actions/download-gateway-build"),
      jobSteps.findIndex(step => step.run === 'cp -a "$PACKAGE_DIR/plugin" ai-gateway/dist'),
      jobSteps.findIndex(step => step.run === "mise run validate-ai-gateway-plugin"),
      jobSteps.findIndex(step => step.name === "Require plugin test results"),
      jobSteps.findIndex(step => step.name === "Archive candidate plugin package"),
    ];
    assert.ok(order.every((index, i) => index >= 0 && (i === 0 || index > order[i - 1])), String(order));
    assert.deepEqual(jobSteps[order[1]!]!.env, { PACKAGE_DIR: "${{ steps.package-build.outputs.directory }}" });
    const packageGate = jobSteps.find(step => step.name === "Require the shared package")!;
    assert.equal(packageGate.env?.BUILD_RESULT, "${{ needs.gateway-build.result }}");
    for (const build of ["success", "failure", "cancelled", "skipped"]) {
      const attempt = spawnSync("bash", ["-c", packageGate.run!], { env: { ...process.env, BUILD_RESULT: build } });
      assert.equal(attempt.status === 0, build === "success");
    }
    const testsGate = jobSteps[order[3]!]!;
    assert.deepEqual(testsGate.env, {
      FRONTEND_RESULT: "${{ needs.plugin-frontend.result }}",
      PLAYWRIGHT_RESULT: "${{ needs.plugin-e2e.result }}",
      HOST_RESULT: "${{ needs.plugin-host.result }}",
      HOST_EXPECTED: pushGuard.replace(" }}", " && 'success' || 'skipped' }}"),
    });
    for (const expected of ["success", "skipped"]) {
      const passed = { ...process.env, HOST_EXPECTED: expected, HOST_RESULT: expected, FRONTEND_RESULT: "success", PLAYWRIGHT_RESULT: "success" };
      assert.equal(spawnSync("bash", ["-c", testsGate.run!], { env: passed }).status, 0);
      for (const key of ["HOST_RESULT", "FRONTEND_RESULT", "PLAYWRIGHT_RESULT"] as const) {
        for (const value of ["success", "failure", "cancelled", "skipped", ""]) {
          if (value === passed[key]) continue;
          assert.notEqual(spawnSync("bash", ["-c", testsGate.run!], { env: { ...passed, [key]: value } }).status, 0, `${key}/${value}`);
        }
      }
    }
    const keep = jobSteps.at(-1)!;
    assert.match(keep.uses!, /^actions\/upload-artifact@[0-9a-f]{40}$/);
    assert.equal(normalize(keep.if), pushGuard);
    assert.deepEqual(keep.with, {
      name: "gateway-candidate-${{ github.sha }}", path: "${{ runner.temp }}/plugin-candidate.tar",
      "if-no-files-found": "error", overwrite: "${{ github.run_attempt != '1' }}", "retention-days": 1,
    });
    const archive = jobSteps.at(-2)!;
    assert.equal(normalize(archive.if), pushGuard);
    assert.equal(archive.run, 'tar -C ai-gateway/dist -cf "$RUNNER_TEMP/plugin-candidate.tar" .');
  });

  it("runs full Gateway source tests independently and fails the existing plugin gate unless both workers succeed", () => {
    const gate = jobs["plugin-validation"]!;
    assert.equal(gate.name, "Validate AI Gateway plugin");
    assert.equal(gate.if, "${{ always() }}");
    assert.deepEqual(needs("plugin-validation"), ["plugin-build", "gateway-test"]);
    assert.notEqual(gate["continue-on-error"], true);
    assert.ok(steps("plugin-validation").every((step) => step["continue-on-error"] !== true));
    for (const worker of ["plugin-build", "gateway-test"]) {
      assert.deepEqual(needs(worker), worker === "plugin-build" ? pluginWorkers : ["changes"]);
      assert.equal(jobs[worker]!.if, "${{ !cancelled() }}");
      assert.notEqual(jobs[worker]!["continue-on-error"], true);
      assert.ok(steps(worker).every((step) => step["continue-on-error"] !== true));
    }
    const sourceTests = steps("gateway-test").find((step) => step.run === "mise run test-ai-gateway")!;
    assert.ok(sourceTests);
    assert.equal(sourceTests.if, "${{ github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true' }}");
    assert.doesNotMatch(commands("plugin-build"), /mise run test-ai-gateway(?:\n|$)/);
    assert.deepEqual(steps("plugin-validation")[0]!.env, {
      PLUGIN_BUILD_RESULT: "${{ needs.plugin-build.result }}",
      GATEWAY_TEST_RESULT: "${{ needs.gateway-test.result }}",
    });
    for (const plugin of ["success", "failure", "cancelled", "skipped"]) {
      for (const gateway of ["success", "failure", "cancelled", "skipped"]) {
        const result = spawnSync("bash", ["-c", steps("plugin-validation")[0]!.run!], {
          env: { ...process.env, PLUGIN_BUILD_RESULT: plugin, GATEWAY_TEST_RESULT: gateway },
        });
        assert.equal(result.status === 0, plugin === "success" && gateway === "success", `${plugin}/${gateway}`);
      }
    }
  });

  it("promotes only the same-run candidate after all plugin checks pass on eligible pushes", () => {
    const jobSteps = steps("plugin-validation");
    assert.equal(jobSteps.length, 4);
    const [download, restore, keep] = jobSteps.slice(1);
    for (const step of [download!, restore!, keep!]) assert.equal(normalize(step.if), pushGuard);
    assert.match(download!.uses!, /^actions\/download-artifact@[0-9a-f]{40}$/);
    assert.deepEqual(download!.with, {
      name: "gateway-candidate-${{ github.sha }}",
      path: "${{ runner.temp }}/plugin-candidate",
    });
    assert.equal(restore!.run, 'mkdir -p ai-gateway/dist\ntar -C ai-gateway/dist -xf "$RUNNER_TEMP/plugin-candidate/plugin-candidate.tar"\n');
    assert.match(keep!.uses!, /^actions\/upload-artifact@[0-9a-f]{40}$/);
    assert.deepEqual(keep!.with, {
      name: "grafana-aigateway-app-${{ github.sha }}",
      path: "ai-gateway/dist",
      "if-no-files-found": "error",
      overwrite: "${{ github.run_attempt != '1' }}",
    });
    const validatedUploads = Object.entries(jobs).flatMap(([job, value]) => (value.steps ?? [])
      .filter((step) => step.uses?.startsWith("actions/upload-artifact@") && step.with?.name === keep!.with!.name)
      .map(() => job));
    assert.deepEqual(validatedUploads, ["plugin-validation"]);
  });

  it("has no image, publication or deployment jobs", () => {
    for (const job of ["image-validation", "publish-ai-gateway-image", "publish-ai-gateway-dev", "deploy-ai-gateway"]) assert.equal(jobs[job], undefined, job);
    for (const job of Object.keys(jobs)) {
      assert.doesNotMatch(commands(job), /docker|Dockerfile|ghcr\.io/i, job);
      for (const step of steps(job)) assert.doesNotMatch(step.uses ?? "", /docker\/|trigger-argo-workflow/, job);
    }
    assert.doesNotMatch(readFileSync(resolve(root, "mise.toml"), "utf8"), /Dockerfile|build-ai-gateway-image|test-ai-gateway-image-source/);
  });

  it("does not run the retired Gateway Cloud publishers or pin writers", () => {
    const workflows = resolve(root, ".github/workflows");
    const files = readdirSync(workflows).filter((file) => /\.ya?ml$/.test(file));
    for (const file of ["publish-ai-gateway-dev.yml", "publish-ai-gateway-ops.yml"]) {
      assert.ok(!files.includes(file), `${file}: the Cloud publisher is retired`);
    }
    for (const file of files) {
      assert.doesNotMatch(
        readFileSync(resolve(workflows, file), "utf8"),
        /gateway-publication-gate\.mjs|updater\/grafana-aigateway-app\/(?:dev|ops)\b/,
        `${file}: must not invoke the retired Gateway Cloud gate or pin writer`,
      );
    }
  });

  it("keeps the required source checks and workers without image automation", () => {
    assert.deepEqual(Object.keys(jobs).sort(), [...source, "build-test", "lint", "plugin-validation", "plugin-build", "gateway-test", "changes", "direct-conformance-test", "gateway-conformance-test",
      "race-shard", "gateway-build", "gateway-build-test", "plugin-frontend", "plugin-e2e", "plugin-host", "gateway-vertex-test", "gateway-conformance-shard"].sort());
    assert.deepEqual(workflow.on.push, { branches: ["main"] });
    assert.ok(Object.hasOwn(workflow.on, "pull_request"));
    assert.deepEqual(Object.keys(workflow.on).sort(), ["merge_group", "pull_request", "push"]);
    assert.deepEqual(workflow.on.merge_group, { types: ["checks_requested"] });
    for (const job of Object.keys(jobs)) {
      dependencies(job);
      assert.notEqual(jobs[job]!.permissions?.packages, "write");
      assert.doesNotMatch(commands(job), /docker (build|buildx|run|login|push)|build-ai-gateway-image|test-ai-gateway-image-source/);
      assert.ok(steps(job).every((step) => !step.uses?.startsWith("docker/")));
    }
  });

  it("cancels superseded PR runs while keeping main runs independent", () => {
    assert.deepEqual(workflow.concurrency, {
      group: "${{ github.workflow }}-${{ github.event.pull_request.number || github.run_id }}",
      "cancel-in-progress": "${{ github.event_name == 'pull_request' }}",
    });
  });

  it("fails the ci gate unless every independent worker succeeds", () => {
    const workers = ["build-test", "lint", "plugin-build", "gateway-test"];
    assert.deepEqual(needs("ci"), workers);
    assert.deepEqual(needs("build-test"), ["changes"]);
    assert.deepEqual(needs("lint"), ["changes"]);
    for (const worker of workers) {
      assert.equal(jobs[worker]!.if, "${{ !cancelled() }}");
      assert.notEqual(jobs[worker]!["continue-on-error"], true);
      assert.ok(steps(worker).every((step) => step["continue-on-error"] !== true));
    }
    const gate = steps("ci")[0] as { env: Record<string, string> };
    assert.deepEqual(gate.env, {
      BUILD_TEST_RESULT: "${{ needs.build-test.result }}",
      LINT_RESULT: "${{ needs.lint.result }}",
      PLUGIN_BUILD_RESULT: "${{ needs.plugin-build.result }}",
      GATEWAY_TEST_RESULT: "${{ needs.gateway-test.result }}",
    });
    const results = ["success", "failure", "cancelled", "skipped"];
    for (const build of results) {
      for (const lint of results) {
        for (const plugin of results) {
          for (const gateway of results) {
            const result = spawnSync("bash", ["-c", commands("ci")], {
              env: { ...process.env, BUILD_TEST_RESULT: build, LINT_RESULT: lint, PLUGIN_BUILD_RESULT: plugin, GATEWAY_TEST_RESULT: gateway },
            });
            assert.equal(result.status === 0, [build, lint, plugin, gateway].every((value) => value === "success"), `${build}/${lint}/${plugin}/${gateway}`);
          }
        }
      }
    }
  });

  it("shares Go module downloads from a successful canonical main build and retains rolling build flavors", () => {
    const action = readFileSync(resolve(root, ".github/actions/cache-go/action.yml"), "utf8");
    const cacheDocument = parseDocument(action);
    assert.deepEqual(cacheDocument.errors, []);
    const cache = cacheDocument.toJS() as { runs: { using: string; steps: Array<{ id: string; run?: string; uses?: string; with?: { key: string; path: string; "restore-keys"?: string } }> } };
    assert.equal(cache.runs.using, "composite");
    const restores = cache.runs.steps.filter((step) => step.uses);
    assert.equal(restores.length, 2);
    assert.ok(restores.every((step) => /^actions\/cache\/restore@[0-9a-f]{40}$/.test(step.uses!)));
    assert.notEqual(restores[0]!.with!.path, restores[1]!.with!.path);
    assert.deepEqual(restores[0]!.with, {
      path: "${{ steps.paths.outputs.module-path }}",
      key: "${{ steps.paths.outputs.module-key }}",
    });
    assert.equal(restores[1]!.with?.key, "${{ steps.paths.outputs.build-key }}");
    assert.deepEqual(restores[1]!.with?.["restore-keys"]?.trim().split("\n"), [
      "${{ steps.paths.outputs.build-content-prefix }}",
      "${{ steps.paths.outputs.build-fallback-content-prefix }}",
      "${{ steps.paths.outputs.seed-content-prefix }}",
      "${{ steps.paths.outputs.weekly-key }}",
      "${{ steps.paths.outputs.build-prefix }}",
      "${{ steps.paths.outputs.build-fallback }}",
      "${{ steps.paths.outputs.seed-prefix }}",
    ]);
    assert.match(action, /hashFiles\('\*\*\/go.mod', '\*\*\/go.sum'\)/);
    assert.match(action, /module-key=\$scope-modules-v3-\$MODULE_INPUTS/);
    assert.match(action, /build_fallback="\$build_base\$BUILD_FLAVOR-"/);
    assert.match(action, /build_prefix="\$build_base\$\{BUILD_SHARD:\+\$BUILD_SHARD-\}\$BUILD_FLAVOR-"/);
    assert.match(action, /date -u \+%G-W%V/);
    assert.doesNotMatch(action, /github\.(job|sha)|lookup-only/);

    const expectedFlavors: Record<string, string> = {
      "race-shard": "race", "gateway-build": "plugin-static-arrow_json_stdlib", "gateway-build-test": "gateway-test-native-race-gatewaytest",
    };
    for (const job of ["build-test", "lint", "race-shard", "module-resolution", "parity-baseline", "integration-test", "direct-conformance-test", "gateway-conformance-test", "gateway-test", "gateway-build", "gateway-build-test"]) {
      assert.deepEqual(needs(job), ["changes"], job);
      const jobSteps = steps(job);
      const cacheIndex = jobSteps.findIndex((step) => step.uses === "./.github/actions/cache-go");
      assert.ok(cacheIndex > jobSteps.findIndex((step) => step.uses?.startsWith("jdx/mise-action@")), job);
      assert.equal(jobSteps[cacheIndex]!.with?.["build-flavor"], expectedFlavors[job], job);
      assert.equal(jobSteps[cacheIndex]!.with?.["build-shard"], job === "race-shard" ? "${{ matrix.shard }}" : undefined, job);
      assert.equal(jobSteps[cacheIndex]!.with?.["seed-flavor"], job === "gateway-build" ? "plugin" : job === "gateway-build-test" ? "race" : undefined);
    }

    const main = "github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'grafana/ai-sdk'";
    const saves = Object.keys(jobs).flatMap((job) => steps(job).filter((step) => step.uses?.startsWith("actions/cache/save@")).map((step) => ({ job, step })));
    assert.ok(saves.every(({ step }) => step.if?.includes(main)));
    const goSaves = saves.filter(({ step }) => step.with?.path !== "~/.cache/ms-playwright");
    assert.deepEqual(goSaves.map(({ job, step }) => [job, step.with?.path]), [
      ["build-test", "${{ steps.go-cache.outputs.module-path }}"],
      ["build-test", "${{ steps.go-cache.outputs.build-path }}"],
      ["lint", "${{ runner.temp }}/golangci-lint"],
      ["race-shard", "${{ steps.go-cache.outputs.build-path }}"],
      ["gateway-build", "${{ steps.go-cache.outputs.build-path }}"],
      ["gateway-build-test", "${{ steps.go-cache.outputs.build-path }}"],
    ]);
    const lintRestore = steps("lint").find((step) => step.name === "Restore lint analysis seed")!;
    assert.match(lintRestore.uses!, /^actions\/cache\/restore@[0-9a-f]{40}$/);
    assert.match(lintRestore.with?.key as string, /^golangci-v3-.*\$\{\{ steps.go-cache.outputs.build-key \}\}$/);
    assert.doesNotMatch(lintRestore.with?.key as string, /github.sha/);
    const lintSave = saves.find(({ job }) => job === "lint")!.step;
    assert.equal(lintSave.if, `\${{ ${main} && steps.lint-cache.outputs.cache-hit != 'true' }}`);
    assert.deepEqual(lintSave.with, { path: lintRestore.with?.path, key: "${{ steps.lint-cache.outputs.cache-primary-key }}" });
    const lintIndex = steps("lint").findIndex((step) => step.run === "mise run lint");
    assert.ok(steps("lint").indexOf(lintRestore) < lintIndex && lintIndex < steps("lint").indexOf(lintSave));
    for (const { job, step } of goSaves.filter(({ job }) => job !== "lint")) {
      const kind = step.with?.path === "${{ steps.go-cache.outputs.module-path }}" ? "module" : "build";
      const checked = ({
        "build-test": "mise run test-short",
        "race-shard": "mise run test-openai-responses-codec",
        "gateway-build": "bash scripts/build-gateway-ci-bundle.sh package",
        "gateway-build-test": "bash scripts/build-gateway-ci-bundle.sh test",
      })[job];
      assert.match(step.uses!, /^actions\/cache\/save@[0-9a-f]{40}$/);
      const ready = job === "gateway-build-test"
        ? " && steps.bundle.outputs.replay-ready == 'true' && steps.bundle.outputs.command-ready == 'true' && steps.bundle.outputs.client-ready == 'true'" : "";
      assert.equal(normalize(step.if), `\${{ ${main} && steps.go-cache.outputs.${kind}-hit != 'true'${ready} }}`);
      assert.deepEqual(step.with, {
        key: `\${{ steps.go-cache.outputs.${kind}-key }}`,
        path: `\${{ steps.go-cache.outputs.${kind}-path }}`,
      });
      const jobSteps = steps(job);
      const producerIndex = jobSteps.findIndex((item) => item.run === checked);
      assert.ok(producerIndex >= 0 && jobSteps.indexOf(step) > producerIndex, job);
    }
  });

  it("refreshes each Go build seed after manifest or compiler changes without losing fallback keys", () => {
    const action = parseDocument(readFileSync(resolve(root, ".github/actions/cache-go/action.yml"), "utf8")).toJS() as {
      runs: { steps: Array<{ id: string; run?: string }> };
    };
    const resolver = action.runs.steps.find(step => step.id === "paths")!.run!;
    const dir = mkdtempSync(join(tmpdir(), "go-cache-key-"));
    try {
      const buildKeys = (hash: string, version: string, week: string, shard = "") => {
        const output = join(dir, `${hash}-${version}-${week}-${shard}`);
        const mock = 'go() { case "$2" in GOVERSION) echo "$TEST_GO";; GOMODCACHE) echo /go/mod;; GOCACHE) echo /go/build;; esac; }\n' +
          'date() { echo "$TEST_WEEK"; }\n';
        const result = spawnSync("bash", ["-eo", "pipefail", "-c", mock + resolver], { encoding: "utf8", env: {
          ...process.env, GITHUB_OUTPUT: output, ImageOS: "ubuntu26", RUNNER_SCOPE: "Linux-X64",
          MODULE_INPUTS: hash, BUILD_FLAVOR: shard ? "race" : "gateway-test-native-race-gatewaytest",
          BUILD_SHARD: shard, SEED_FLAVOR: shard ? "" : "race", TEST_GO: version, TEST_WEEK: week,
        } });
        assert.equal(result.status, 0, result.stderr);
        return Object.fromEntries(readFileSync(output, "utf8").trim().split("\n").map(line => line.split("=", 2)));
      };
      const oldHash = "a".repeat(64);
      const newHash = "b".repeat(64);
      const current = buildKeys(oldHash, "go1.27.5", "2026-W51");
      const deps = buildKeys(newHash, "go1.27.5", "2026-W51");
      const go = buildKeys(oldHash, "go1.27.6", "2026-W51");
      const next = buildKeys(oldHash, "go1.27.5", "2026-W52");
      const prefix = "Linux-X64-go1.27.5-ubuntu26-build-v3-gateway-test-native-race-gatewaytest-";
      assert.equal(current["build-key"], `${prefix}${oldHash}-2026-W51`);
      assert.equal(deps["build-key"], `${prefix}${newHash}-2026-W51`);
      assert.equal(current["weekly-key"], `${prefix}2026-W51`);
      assert.equal(deps["weekly-key"], current["weekly-key"]);
      assert.notEqual(go["build-prefix"], current["build-prefix"]);
      assert.notEqual(next["build-key"], current["build-key"]);
      assert.equal(next["build-content-prefix"], current["build-content-prefix"]);
      const racePrefix = "Linux-X64-go1.27.5-ubuntu26-build-v3-";
      assert.equal(deps["seed-content-prefix"], `${racePrefix}race-${newHash}-`);
      const { shard: shards } = jobs["race-shard"]!.strategy!.matrix as { shard: string[] };
      const shardKeys = new Set<string>();
      for (const shard of shards) {
        const currentShard = buildKeys(oldHash, "go1.27.5", "2026-W51", shard);
        const updatedShard = buildKeys(newHash, "go1.27.5", "2026-W51", shard);
        assert.equal(currentShard["build-key"], `${racePrefix}${shard}-race-${oldHash}-2026-W51`);
        assert.equal(updatedShard["build-key"], `${racePrefix}${shard}-race-${newHash}-2026-W51`);
        assert.equal(updatedShard["weekly-key"], `${racePrefix}${shard}-race-2026-W51`);
        assert.equal(updatedShard["build-fallback-content-prefix"], `${racePrefix}race-${newHash}-`);
        assert.equal(updatedShard["build-fallback"], `${racePrefix}race-`);
        shardKeys.add(updatedShard["build-key"]);
      }
      assert.equal(shardKeys.size, 4);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("restores the existing pnpm download store before workspace installs without adding writers", () => {
    const actionPath = "./.github/actions/restore-pnpm-store";
    const actionDoc = parseDocument(readFileSync(resolve(root, actionPath, "action.yml"), "utf8"));
    assert.deepEqual(actionDoc.errors, []);
    const action = actionDoc.toJS() as { runs: { using: string; steps: Array<{ id?: string; run?: string; uses?: string; with?: Record<string, unknown> }> } };
    assert.equal(action.runs.using, "composite");
    assert.equal(action.runs.steps.length, 2);
    const [pathStep, restore] = action.runs.steps;
    assert.equal(pathStep?.id, "pnpm-store");
    assert.match(pathStep?.run ?? "", /pnpm store path --silent/);
    assert.match(restore?.uses ?? "", /^actions\/cache\/restore@[0-9a-f]{40}$/);
    assert.deepEqual(restore?.with, {
      path: "${{ steps.pnpm-store.outputs.path }}",
      key: "${{ runner.os }}-pnpm-${{ hashFiles('pnpm-lock.yaml') }}",
      "restore-keys": "${{ runner.os }}-pnpm-\n",
    });
    const installs = {
      "race-shard": "mise run test-openai-chat-completions-adapter",
      "module-resolution": "mise run test-ci-workflow",
      "parity-baseline": "mise run validate-parity-baseline",
      "gateway-conformance-test": "mise deps install --only test",
      "gateway-build": "bash scripts/build-gateway-ci-bundle.sh package",
      "gateway-build-test": "mise deps install --only test",
      "plugin-frontend": "mise deps install --only test",
      "plugin-e2e": "mise deps install --only test",
      "plugin-host": "mise run test-ai-gateway-command",
      "gateway-vertex-test": "mise run test-conformance-gateway-vertex",
      "gateway-conformance-shard": "mise deps install --only test",
      "conformance-test": "mise deps install --only test",
    };
    const consumers = Object.keys(jobs).filter((job) => steps(job).some((step) => step.uses === actionPath));
    assert.deepEqual(consumers.sort(), Object.keys(installs).sort());
    for (const [job, install] of Object.entries(installs)) {
      const jobSteps = steps(job);
      const index = jobSteps.findIndex((step) => step.uses === actionPath);
      assert.ok(index > jobSteps.findIndex((step) => step.uses?.startsWith("jdx/mise-action@")), job);
      assert.ok(index < jobSteps.findIndex((step) => step.run?.split("\n").includes(install)), job);
    }
    for (const job of ["integration-test", "direct-conformance-test"]) {
      const producer = steps(job).find((step) => step.uses?.startsWith("actions/cache@") && step.with?.path === restore?.with?.path);
      assert.equal(producer?.with?.key, restore?.with?.key, job);
      assert.equal(producer?.with?.["restore-keys"], restore?.with?.["restore-keys"], job);
    }
    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    assert.match(mise.split("[deps.test]")[1]!.split(/\n\[/)[0]!, /run = "pnpm install --frozen-lockfile"/);
  });

  it("keeps direct and Gateway harness checks independent of the build", () => {
    for (const job of ["direct-conformance-test", "gateway-conformance-test"]) {
      assert.deepEqual(needs(job), ["changes"]);
      assert.equal(jobs[job]!.if, "${{ !cancelled() }}");
      assert.notEqual(jobs[job]!["continue-on-error"], true);
    }
    const direct = steps("direct-conformance-test");
    const setup = direct.find(step => step.id === "direct-test-deps")!;
    const run = direct.find(step => step.id === "conformance")!;
    const summary = direct.find(step => step.name === "Conformance test summary")!;
    assert.equal(setup.if, run.if);
    assert.equal(run.env?.GOFLAGS, "-count=1");
    assert.match(run.run!, /mise run test-conformance\b/);
    assert.match(run.run!, /tee "\$RUNNER_TEMP\/conformance-output\.txt"/);
    assert.match(run.run!, /echo "exit_code=\$\{PIPESTATUS\[0\]\}" >> "\$GITHUB_OUTPUT"/);
    assert.match(summary.if!, /always\(\) && steps\.conformance\.outcome != 'skipped'/);
    assert.match(summary.run!, /^exit "\$\{\{ steps\.conformance\.outputs\.exit_code \}\}"$/m);
    assert.ok(direct.indexOf(setup) < direct.indexOf(run) && direct.indexOf(run) < direct.indexOf(summary));
    const task = readFileSync(resolve(root, "mise.toml"), "utf8").split("[tasks.test-conformance]")[1]!.split(/\n\[/)[0]!;
    assert.match(task, /^mise run typecheck-conformance$/m);
    assert.match(task, /^cd test\/conformance && .*\bgo test -tags conformance -v \.\/\.\.\.$/m);
    assert.match(commands("gateway-conformance-test"), /pnpm --filter @ai-sdk\/conformance-tools test:gateway/);
    assert.doesNotMatch(commands("gateway-conformance-test"), /typecheck-conformance|test-conformance-gateway-harness|conformance -- --lane/);
    const vertex = "gateway-vertex-test";
    assert.deepEqual(needs(vertex), ["changes", "gateway-build-test"]);
    assert.equal(jobs[vertex]!.if, jobs["gateway-build-test"]!.if);
    assert.match(steps(vertex)[0]!.run!, /test "\$TEST_RESULT" = success && test "\$COMMAND_READY" = true/);
    assert.equal(steps(vertex)[0]!.env?.COMMAND_READY, "${{ needs.gateway-build-test.outputs.command-ready }}");
    assert.equal(steps(vertex).find(step => step.run === "mise run test-conformance-gateway-vertex")?.env?.AI_GATEWAY_CI_TEST_DIR,
      "${{ steps.test-build.outputs.directory }}");
  });

  it("fails the aggregate unless all expected results match the event path", () => {
    const aggregate = "conformance-test";
    assert.deepEqual(needs(aggregate), ["changes", "direct-conformance-test", "gateway-conformance-test", "gateway-build", "gateway-build-test", "gateway-vertex-test", "gateway-conformance-shard"]);
    const gate = steps(aggregate).at(-1)!;
    assert.equal(gate.if, "${{ always() }}");
    assert.equal(gate.env?.DOCS_ONLY, "${{ github.event_name == 'pull_request' && needs.changes.result == 'success' && needs.changes.outputs.docs_only == 'true' }}");
    assert.equal(gate.env?.MERGE_RESULT, "${{ steps.merge.outcome }}");
    const workers = { DIRECT: "direct-conformance-test", HARNESS: "gateway-conformance-test", PACKAGE: "gateway-build", BUILD: "gateway-build-test",
      VERTEX: "gateway-vertex-test", SHARD: "gateway-conformance-shard" };
    for (const [key, worker] of Object.entries(workers)) assert.equal(gate.env?.[key + "_RESULT"], "${{ needs." + worker + ".result }}");
    const check = (env: Record<string, string>) => spawnSync("bash", ["-c", gate.run!], { env: { ...process.env, ...env } }).status;
    for (const docs of ["false", "true"]) {
      const fields = ["DIRECT", "HARNESS", "PACKAGE", "BUILD", "VERTEX", "SHARD", "MERGE"].map(key => key + "_RESULT");
      const required = Object.fromEntries(fields.map((key, i) => [key, docs === "true" && i >= 2 ? "skipped" : "success"]));
      assert.equal(check({ ...required, DOCS_ONLY: docs }), 0);
      for (const key of fields) {
        for (const result of ["success", "failure", "cancelled", "skipped", ""]) {
          if (result !== required[key]) assert.notEqual(check({ ...required, DOCS_ONLY: docs, [key]: result }), 0, key);
        }
      }
    }
  });

  it("uses verified same-attempt builds and reconciles replay shards", () => {
    const build = "gateway-build";
    const helpers = "gateway-build-test";
    const shard = "gateway-conformance-shard";
    const aggregate = "conformance-test";
    assert.deepEqual(needs(build), ["changes"]);
    assert.deepEqual(needs(helpers), ["changes"]);
    assert.deepEqual(needs(shard), [build, helpers]);
    assert.equal(jobs[shard]!.if, "${{ needs.gateway-build-test.outputs.replay-ready == 'true' && needs.gateway-build-test.outputs.client-ready == 'true' && needs.gateway-build-test.outputs.shard-count != '' }}");
    assert.equal(jobs[shard]!.strategy?.["fail-fast"], false);
    assert.equal(jobs[shard]!.strategy?.matrix, "${{ fromJSON(needs.gateway-build-test.outputs.matrix) }}");
    assert.notEqual(jobs[shard]!["continue-on-error"], true);
    assert.equal(jobs[helpers]!.outputs?.matrix, "${{ steps.plan.outputs.matrix }}");
    assert.equal(jobs[build]!.outputs?.matrix, undefined);
    for (const [job, id, binaryJob] of [[shard, "package-build", build], [shard, "test-build", helpers],
      ["gateway-vertex-test", "test-build", helpers], ["plugin-build", "package-build", build],
      ["plugin-e2e", "package-build", build], ["plugin-host", "test-build", helpers]]) {
      const restore = steps(job).find(step => step.id === id)!;
      assert.equal(restore.uses, "./.github/actions/download-gateway-build");
      assert.equal(restore.with?.["artifact-name"], "${{ needs." + binaryJob + ".outputs.artifact-name }}");
      assert.equal(restore.with?.sha256, "${{ needs." + binaryJob + ".outputs.sha256 }}");
      assert.equal(restore.with?.kind, binaryJob === helpers ? "test" : undefined);
    }
    const replay = steps(shard).find(step => step.name === "Replay assigned rows")!;
    assert.equal(replay.env?.SHARD, "${{ matrix.shard }}");
    assert.equal(replay.env?.PACKAGE_DIR, "${{ steps.package-build.outputs.directory }}");
    assert.equal(replay.env?.AI_GATEWAY_CI_TEST_DIR, "${{ steps.test-build.outputs.directory }}");
    assert.match(replay.run!, /mise run gateway-conformance -- --shard "\$SHARD"/);
    assert.doesNotMatch(replay.run!, /--(?:row|scenario|backend|client|lane)\b|secrets\.|record-conformance/);
    const pin = readFileSync(resolve(root, "ai-gateway/docker-compose.yaml"), "utf8").match(/grafana_version: \$\{GRAFANA_VERSION:-(nightly@sha256:[0-9a-f]{64})\}/)?.[1];
    assert.ok(pin);
    assert.equal(replay.env?.GRAFANA_VERSION, pin);
    const upload = steps(shard).find(step => step.name === "Upload Gateway conformance shard evidence")!;
    assert.equal(upload.if, "${{ always() }}");
    assert.equal(upload.with?.name, "gateway-conformance-shard-${{ github.sha }}-${{ github.run_attempt }}-${{ matrix.index }}");
    const download = steps(aggregate).find(step => step.name === "Download current-attempt shard evidence")!;
    assert.equal(download.with?.pattern, "gateway-conformance-shard-${{ github.sha }}-${{ github.run_attempt }}-*");
    assert.equal(download.with?.["merge-multiple"], undefined);
    const merge = steps(aggregate).find(step => step.id === "merge")!;
    assert.equal(merge.env?.SHARD_COUNT, "${{ needs.gateway-build-test.outputs.shard-count }}");
    assert.match(merge.run!, /gateway-conformance-shards\.mts merge/);
    const merged = steps(aggregate).find(step => step.name === "Upload merged conformance evidence")!;
    for (const evidence of [upload, merged]) {
      assert.equal(evidence.with?.["retention-days"], 14);
      assert.equal(evidence.with?.["if-no-files-found"], "error");
    }
  });

  it("publishes the package independently of test readiness and archives each producer separately", () => {
    const script = readFileSync(resolve(root, "scripts/build-gateway-ci-bundle.sh"), "utf8");
    const stubs = 'git() { if [[ "$1" == rev-parse ]]; then echo "$GITHUB_SHA"; fi; }\n' +
      'pnpm() { [[ "$MODE" == test ]] || return 99; mkdir -p "$RUNNER_TEMP/gateway-ci-payload/binaries"; ' +
      'printf "%s\\n" "$RECEIPT" > "$RUNNER_TEMP/gateway-ci-payload/binaries/build.json"; return "$BUILD_EXIT"; }\n' +
      'mise() { [[ "$MODE" == package && "$*" == "run build-ai-gateway-plugin" ]] || return 99; ' +
      '[[ "$BUILD_EXIT" == 0 ]] || return "$BUILD_EXIT"; mkdir -p ai-gateway/dist; echo "$GITHUB_SHA" > ai-gateway/dist/SOURCE_REVISION; }\n';
    for (const [mode, code] of [["package", 0], ["package", 8], ["test", 0], ["test", 9]] as const) {
      const directory = mkdtempSync(join(tmpdir(), "gateway-ci-build-test-"));
      try {
        const revision = "b".repeat(40);
        const stem = mode === "package" ? "gateway-ci-build" : "gateway-ci-test";
        const archive = join(directory, stem + ".tar");
        const output = join(directory, "outputs");
        const result = spawnSync("bash", ["-c", stubs + script, "build", mode], { cwd: directory, encoding: "utf8", env: {
          ...process.env, RUNNER_TEMP: directory, GITHUB_OUTPUT: output, GITHUB_SHA: revision, GITHUB_RUN_ATTEMPT: "1",
          MODE: mode, BUILD_EXIT: String(code), RECEIPT: JSON.stringify({ replayReady: false, commandReady: true, clientReady: true }),
        } });
        assert.equal(result.status, code, result.stderr);
        assert.equal(existsSync(archive), code === 0);
        assert.equal(existsSync(output), code === 0);
        if (code !== 0) continue;
        const values = readFileSync(output, "utf8");
        const digest = createHash("sha256").update(readFileSync(archive)).digest("hex");
        assert.ok(values.includes("artifact-name=" + stem + "-" + revision + "-1\n"));
        assert.ok(values.includes("sha256=" + digest + "\n"));
        assert.equal(values.includes("replay-ready=false\ncommand-ready=true\nclient-ready=true\n"), mode === "test");
        const entries = spawnSync("tar", ["-tf", archive], { encoding: "utf8" });
        assert.equal(entries.status, 0);
        assert.equal(entries.stdout.includes("./plugin/SOURCE_REVISION"), mode === "package");
        assert.equal(entries.stdout.includes("./binaries/build.json"), mode === "test");
        assert.doesNotMatch(entries.stdout, /\.pem/);
      } finally {
        rmSync(directory, { recursive: true, force: true });
      }
    }
  });

  it("rejects stale or corrupt transfers for both build archives and exposes only an output", () => {
    const contents = readFileSync(resolve(root, ".github/actions/download-gateway-build/action.yml"), "utf8");
    assert.doesNotMatch(contents, /GITHUB_ENV/);
    const action = parseDocument(contents).toJS() as {
      outputs: Record<string, { value: string }>;
      runs: { steps: Array<{ run?: string; uses?: string; with?: Record<string, string> }> };
    };
    assert.equal(action.outputs.directory.value, "${{ steps.unpack.outputs.directory }}");
    const [identity, download, unpack] = action.runs.steps;
    assert.match(download.uses!, /^actions\/download-artifact@[0-9a-f]{40}$/);
    assert.equal(download.with?.name, "${{ inputs.artifact-name }}");
    for (const [kind, stem] of [["package", "gateway-ci-build"], ["test", "gateway-ci-test"]]) {
      const dir = mkdtempSync(join(tmpdir(), "gateway-ci-transfer-"));
      try {
        const archiveDir = join(dir, stem + "-download");
        const archive = join(archiveDir, stem + ".tar");
        mkdirSync(archiveDir);
        const source = join(dir, "source");
        mkdirSync(source);
        writeFileSync(join(source, "witness"), "candidate content");
        assert.equal(spawnSync("tar", ["-C", source, "-cf", archive, "."]).status, 0);
        const revision = "a".repeat(40);
        const artifact = stem + "-" + revision + "-2";
        const sha = createHash("sha256").update(readFileSync(archive)).digest("hex");
        const output = join(dir, "output");
        const env = { ...process.env, RUNNER_TEMP: dir, GITHUB_OUTPUT: output, GITHUB_SHA: revision, GITHUB_RUN_ATTEMPT: "2" };
        const run = (script: string, vars: Record<string, string>) =>
          spawnSync("bash", ["-eo", "pipefail", "-c", script], { env: { ...env, ...vars }, encoding: "utf8" });
        for (const [requestedKind, name] of [[kind, artifact.slice(0, -1) + "1"], [kind, artifact.replace(revision, "b".repeat(40))],
          [kind === "package" ? "test" : "package", artifact]]) {
          assert.notEqual(run(identity.run!, { ARTIFACT_KIND: requestedKind, ARTIFACT_NAME: name }).status, 0);
          assert.equal(existsSync(output), false);
        }
        assert.equal(run(identity.run!, { ARTIFACT_KIND: kind, ARTIFACT_NAME: artifact }).status, 0);
        for (const digest of ["", "not-a-digest", "0".repeat(64)]) {
          assert.notEqual(run(unpack.run!, { ARCHIVE_STEM: stem, EXPECTED_SHA256: digest }).status, 0);
          assert.equal(existsSync(join(dir, stem)), false);
          assert.equal(readFileSync(output, "utf8"), "stem=" + stem + "\n");
        }
        const verified = run(unpack.run!, { ARCHIVE_STEM: stem, EXPECTED_SHA256: sha });
        assert.equal(verified.status, 0, verified.stderr);
        assert.equal(readFileSync(join(dir, stem, "witness"), "utf8"), "candidate content");
        assert.equal(readFileSync(output, "utf8"), "stem=" + stem + "\ndirectory=" + join(dir, stem) + "\n");
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    }
  });

  it("keeps both offline freshness checks required without repeating them on each shard", () => {
    const job = "gateway-conformance-test";
    const recorded = steps(job).find(step => step.id === "recorded-inbound")!;
    const setup = steps(job).find(step => step.id === "gateway-test-deps")!;
    assert.equal(setup.run, "mise deps install --only test");
    assert.notEqual(setup["continue-on-error"], true);
    assert.equal(recorded.if, "${{ (github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true') && !cancelled() && steps.gateway-test-deps.outcome == 'success' }}");
    assert.equal(recorded.shell, "bash");
    assert.equal(recorded["continue-on-error"], undefined);
    assert.ok(steps(job).indexOf(setup) < steps(job).indexOf(recorded));
    assert.equal(Object.keys(jobs).filter(owner => commands(owner).includes("CONFORMANCE_CHECK=1 pnpm")).join(), job);
    const stubs = "pnpm() {\n" +
      '  [[ "$*" == "--filter @ai-sdk/conformance-tools generate" ]] || return 99\n' +
      '  [[ "$CONFORMANCE_CHECK:${SCENARIO+x}:${ANTHROPIC_API_KEY+x}:${ANTHROPIC_AUTH_TOKEN+x}:${OPENAI_API_KEY+x}:${OPENAI_COMPATIBLE_API_KEY+x}" == 1::::: ]] || return 99\n' +
      '  echo "$CONFORMANCE_PROFILE"\n' +
      '  case "$CONFORMANCE_PROFILE" in openai-chat) return "$CHAT_EXIT";; anthropic-messages) return "$MESSAGES_EXIT";; *) return 99;; esac\n}\n';
    for (const [chat, messages, expected] of [[7, 0, 7], [0, 9, 9], [0, 0, 0]]) {
      const run = spawnSync("bash", ["-eo", "pipefail", "-c", stubs + recorded.run!], { env: {
        ...process.env, CHAT_EXIT: String(chat), MESSAGES_EXIT: String(messages), SCENARIO: "must-unset",
        ANTHROPIC_API_KEY: "dummy", ANTHROPIC_AUTH_TOKEN: "dummy", OPENAI_API_KEY: "dummy", OPENAI_COMPATIBLE_API_KEY: "dummy",
      }, encoding: "utf8" });
      assert.equal(run.status, expected, run.stderr);
      assert.equal(run.stdout.trim(), chat ? "openai-chat" : "openai-chat\nanthropic-messages");
    }
  });

  it("runs both official Gateway contract tasks exactly once in the contracts shard", () => {
    for (const task of ["test-openai-chat-completions-adapter", "test-openai-responses-codec"]) {
      const callers = Object.keys(jobs).flatMap(job => steps(job).filter(step => step.run === `mise run ${task}`).map(step => ({ job, step })));
      assert.deepEqual(callers.map(({ job }) => job), ["race-shard"]);
      const contract = callers[0]!.step;
      assert.equal(contract.if, "${{ matrix.shard == 'contracts' }}");
      assert.equal(contract.env?.GOFLAGS, undefined);
    }
    for (const [job, task] of [["build-test", "test-short"], ["gateway-test", "test-ai-gateway"]]) {
      const other = steps(job!).find((step) => step.run === `mise run ${task}`);
      assert.equal(other?.env?.GOFLAGS, "-tags=ci_separate_chat_completions_contract", job);
      assert.notEqual(other?.["continue-on-error"], true);
    }

    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    const task = mise.split("[tasks.test-openai-chat-completions-adapter]")[1]!.split(/\n\[/)[0]!;
    assert.match(task, /AI_SDK_CHAT_CONTRACT_BIN_DIR=\$\(mktemp -d\)/);
    assert.match(task, /build-command-contract.sh[\s\S]*go test -v -race -count=1 \.\/test\/openai-chat-completions-adapter/);
    assert.match(task, /pnpm --filter @ai-sdk\/openai-chat-completions-adapter-contract test\b/);
    assert.match(mise.split("[tasks.test-openai-responses-codec]")[1]!.split(/\n\[/)[0]!, /go test -race -count=1 \.\/test\/openai-responses-codec\/\.\.\./);
    for (const file of ["command_test.go", "catalog_test.go"]) {
      const goContract = readFileSync(resolve(root, "ai-gateway/test/openai-chat-completions-adapter", file), "utf8");
      assert.match(goContract, /^\/\/go:build !ci_separate_chat_completions_contract/);
    }
  });

  it("builds command contracts with test-only trust only when explicitly selected", async (t) => {
    const gateway = resolve(root, "ai-gateway");
    const builder = join(gateway, "scripts/build-command-contract.sh");
    for (const { name, flags, tag, status, env } of [
      { name: "default", flags: [], tag: [], status: 0, env: {} },
      { name: "loopback TLS", flags: ["--replay-tls"], tag: ["-tags=gatewaytest"], status: 0, env: { GOWORK: "auto" } },
      { name: "unknown flag", flags: ["--unexpected"], tag: [], status: 2, env: {} },
    ]) {
      await t.test(name, () => {
        const dir = mkdtempSync(join(tmpdir(), "gateway-command-build-"));
        try {
          const output = join(dir, "invocation output");
          const trace = join(dir, "go-argv");
          mkdirSync(output);
          writeFileSync(join(dir, "go"), '#!/bin/sh\nprintf \'%s\\0\' "GOWORK=$GOWORK" "GOFLAGS=$GOFLAGS" "$PWD" "$@" \'\' >> "$GO_ARGV_TRACE"\n', { mode: 0o700 });
          const result = spawnSync("bash", [builder, output, ...flags], {
            cwd: root, encoding: "utf8", env: { PATH: `${dir}:${process.env.PATH}`, GO_ARGV_TRACE: trace, ...env },
          });
          assert.ifError(result.error);
          assert.equal(result.status, status, result.stderr);
          if (status !== 0) {
            assert.equal(existsSync(trace), false, "invalid options must not invoke Go");
            return;
          }
          assert.deepEqual(readFileSync(trace, "utf8").split("\0"), [
            "GOWORK=off", "GOFLAGS=", gateway, "build", "-race", "-mod=readonly", ...tag, "-o", join(output, "gateway"), "./pkg", "",
            "GOWORK=off", "GOFLAGS=", gateway, "build", "-race", "-mod=readonly", "-o", join(output, "plugin-host"), "./test/platformhost/cmd/plugin-host", "", "",
          ]);
        } finally {
          rmSync(dir, { recursive: true, force: true });
        }
      });
    }
  });
});


describe("Go module release activation", () => {
  it("allows only the all mode on canonical main pushes and passes it to the publisher", () => {
    const releaseDocument = parseDocument(readFileSync(resolve(root, ".github/workflows/release-please.yml"), "utf8"));
    assert.deepEqual(releaseDocument.errors, []);
    const release = releaseDocument.toJS() as { on: unknown; jobs: typeof jobs };
    assert.deepEqual(release.on, { push: { branches: ["main"] } });
    assert.deepEqual(Object.keys(release.jobs), ["release-please"]);
    const job = release.jobs["release-please"]!;
    assert.equal(normalize(job.if),
      "${{ github.repository == 'grafana/ai-sdk' && github.event_name == 'push' && github.ref == 'refs/heads/main' && vars.RELEASE_MODE == 'all' }}");
    const [guard, ...afterGuard] = job.steps!;
    assert.equal(guard?.env?.RELEASE_MODE, "${{ vars.RELEASE_MODE }}");
    const command = 'test "$RELEASE_MODE" = all';
    assert.equal(guard?.run, command);
    assert.notEqual(guard?.["continue-on-error"], true);
    assert.ok(afterGuard.every(step => step.if === undefined));
    for (const mode of ["all", "ALL", "libraries", ""]) {
      const { status } = spawnSync("bash", ["-c", command], { env: { ...process.env, RELEASE_MODE: mode } });
      assert.equal(status, mode === "all" ? 0 : 1, mode);
    }
    const publisher = afterGuard.find(step => step.run === "node release/tooling/publish.mjs");
    assert.equal(publisher?.env?.RELEASE_MODE, "${{ vars.RELEASE_MODE }}");
    assert.equal(publisher?.env?.RELEASE_LIBRARY_MODE, undefined);
  });
});

describe("documentation-only CI selection", () => {
  const workers = ["build-test", "lint", "module-resolution", "parity-baseline", "integration-test", "plugin-build", "plugin-frontend", "gateway-test", "direct-conformance-test", "gateway-conformance-test"];

  it("only bypasses heavy steps for an explicitly successful docs-only PR classification", () => {
    for (const producer of ["gateway-build", "gateway-build-test"]) {
      assert.equal(jobs[producer]!.if, "${{ !cancelled() && (" + sourceGuard + ") }}");
    }
    for (const worker of workers) {
      const job = jobs[worker]!;
      assert.deepEqual(needs(worker), worker === "plugin-build" ? pluginWorkers : ["changes"]);
      assert.equal(job.if, "${{ !cancelled() }}");
      assert.notEqual(job["continue-on-error"], true);
      assert.equal(steps(worker)[0]?.name, "Report documentation-only selection");
      for (const step of steps(worker)) {
        if (step.name === "Report documentation-only selection") {
          assert.equal(step.if, "${{ github.event_name == 'pull_request' && needs.changes.result == 'success' && needs.changes.outputs.docs_only == 'true' }}");
          assert.ok(step.run?.startsWith("echo "));
        } else if (["Archive candidate plugin package", "Keep candidate plugin package"].includes(step.name ?? "")) {
          assert.equal(normalize(step.if), pushGuard);
        } else if (!step.uses?.startsWith("actions/cache/save@")) {
          assert.ok(step.if?.includes(sourceGuard), `${worker}: ${step.name ?? step.uses} lacks fail-closed guard`);
        }
      }
    }
    const expression = sourceGuard.replaceAll("github.event_name", "event").replaceAll("needs.changes.result", "result").replaceAll("needs.changes.outputs.docs_only", "output");
    const run = new Function("event", "result", "output", `return ${expression}`);
    for (const event of ["pull_request", "push", "merge_group"]) {
      for (const result of ["success", "failure", "cancelled", "skipped", ""]) {
        for (const output of ["true", "false", "", undefined]) {
          assert.equal(run(event, result, output), !(event === "pull_request" && result === "success" && output === "true"));
        }
      }
    }
  });

  it("always lints documentation and compares the complete PR trees without API file limits", () => {
    assert.equal(jobs["docs-lint"]!.if, undefined);
    assert.deepEqual(needs("docs-lint"), []);
    assert.ok(steps("docs-lint").every(step => step.if === undefined));
    assert.match(commands("docs-lint"), /mise run lint-docs/);
    assert.match(readFileSync(resolve(root, "mise.toml"), "utf8").split("[tasks.lint-docs]")[1]!.split(/\n\[/)[0]!,
      /node --test ai-gateway\/scripts\/doc-links\.test\.mjs/);
    const checkout = steps("changes").find(step => step.uses?.startsWith("actions/checkout@"))!;
    assert.equal(checkout.with?.["fetch-depth"], 0);
    const classifier = steps("changes").find(step => step.run?.includes("ci_docs_only.py"))!;
    assert.equal(classifier.env?.BASE_SHA, "${{ github.event.pull_request.base.sha }}");
    assert.equal(classifier.env?.HEAD_SHA, "${{ github.event.pull_request.head.sha }}");
    assert.match(readFileSync(resolve(root, "mise.toml"), "utf8"), /python3 -m unittest discover -s scripts -p test_ci_docs_only.py/);
  });
});

describe("merge queue readiness", () => {
  const workflows = resolve(root, ".github/workflows");
  const load = (file: string) => {
    const parsed = parseDocument(readFileSync(resolve(workflows, file), "utf8"));
    assert.deepEqual(parsed.errors, []);
    return parsed.toJS() as { on: Record<string, unknown>; jobs: typeof jobs };
  };
  const requiredCheckWorkflows = ["ci.yml", "conventional-commits.yml", "openspec.yml", "release-readiness.yml"];
  const requiredChecks = [...source, "Validate Changes", "release-readiness", "check"];
  const pullRequestOnly = "${{ github.event_name == 'pull_request' }}";
  const mergeGroupOnly = "${{ github.event_name == 'merge_group' }}";
  const pullRequestScoped = [
    pullRequestOnly,
    "steps.files.outputs.has_openspec == 'true'",
    "steps.info.outputs.status == 'active' || steps.info.outputs.status == 'too-many'",
  ];

  it("triggers every workflow that reports a required check on merge groups", () => {
    for (const file of requiredCheckWorkflows) {
      assert.deepEqual(load(file).on.merge_group, { types: ["checks_requested"] }, file);
    }
    const reporters = requiredCheckWorkflows.flatMap((file) => Object.entries(load(file).jobs).map(([id, job]) => job.name ?? id));
    for (const check of requiredChecks) {
      assert.equal(reporters.filter((name) => name === check).length, 1, `${check} must have exactly one reporting job`);
    }
  });

  it("keeps release and publication workflows off merge group runs and queue branches", () => {
    const others = readdirSync(workflows).filter((name) => name.endsWith(".yml") && !requiredCheckWorkflows.includes(name));
    assert.ok(others.includes("release-please.yml"));
    for (const file of others) {
      const triggers = load(file).on;
      assert.equal(typeof triggers, "object", file);
      assert.ok(!Array.isArray(triggers) && triggers !== null, `${file} must name its triggers`);
      for (const event of ["merge_group", "workflow_run", "pull_request", "pull_request_target"]) {
        assert.equal(triggers[event], undefined, `${file} must not run on ${event}`);
      }
      assert.ok(triggers.push === undefined || JSON.stringify(triggers.push) === '{"branches":["main"]}', `${file} must not run for queue branches`);
    }
  });

  it("validates pull request metadata only on the pull request and reports success on a merge group", () => {
    for (const file of ["conventional-commits.yml", "openspec.yml", "release-readiness.yml"]) {
      const [job, ...rest] = Object.values(load(file).jobs);
      assert.equal(rest.length, 0, file);
      const reports = job!.steps!.filter((step) => step.if === mergeGroupOnly);
      assert.equal(reports.length, 1, file);
      assert.ok(reports[0]!.run?.startsWith("echo "), file);
      for (const step of job!.steps!.filter((item) => item !== reports[0])) {
        assert.ok(pullRequestScoped.includes(step.if ?? ""), `${file}: ${step.name ?? step.uses} must not run for a merge group`);
      }
    }
  });
});
