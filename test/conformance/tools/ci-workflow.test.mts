import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { setTimeout as delay } from "node:timers/promises";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { parseAllDocuments, parseDocument } from "yaml";

const root = resolve(import.meta.dirname, "../../..");
const document = parseDocument(readFileSync(resolve(root, ".github/workflows/ci.yml"), "utf8"));
assert.deepEqual(document.errors, []);
const workflow = document.toJS() as { concurrency: { group: string; "cancel-in-progress": string }; on: { push: { branches: string[]; tags?: string[] }; pull_request: unknown; merge_group: unknown }; jobs: Record<string, { name?: string; if?: string; needs?: string | string[]; permissions?: Record<string, string>; concurrency?: unknown; uses?: string; with?: Record<string, unknown>; "continue-on-error"?: boolean; steps?: Array<{ name?: string; id?: string; shell?: string; if?: string; run?: string; uses?: string; env?: Record<string, string>; with?: Record<string, unknown>; "continue-on-error"?: boolean; "timeout-minutes"?: number }> }> };
const jobs = workflow.jobs;
const source = ["ci", "race", "docs-lint", "module-resolution", "parity-baseline", "integration-test", "conformance-test"];
const pushGuard = "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'grafana/ai-sdk' }}";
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
      assert.equal(jobs[job]!.if, job === "ci" || job === "conformance-test" ? "${{ always() }}" : job === "docs-lint" ? undefined : "${{ !cancelled() }}", `${job} must run on PR and push`);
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
    assert.match(commands("race"), /mise run test-race/);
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
    const plugin = steps("plugin-build");
    const command = plugin.find((step) => step.run === "mise run test-ai-gateway-command");
    const keep = plugin.find((step) => step.name === "Keep candidate plugin package");
    assert.ok(command);
    assert.ok(keep);
    assert.equal(normalize(command.if), pushGuard);
    assert.equal(normalize(command.if), normalize(keep.if));
    assert.notEqual(command["continue-on-error"], true);
    assert.ok(plugin.indexOf(command) < plugin.indexOf(keep));
  });

  it("validates the plugin package on pull requests and keeps it only for eligible pushes", () => {
    const job = jobs["plugin-build"];
    assert.ok(job, "missing plugin build job");
    assert.equal(job.if, "${{ !cancelled() }}", "plugin validation must run despite classification failure");
    const jobSteps = steps("plugin-build");
    assert.ok(jobSteps.some((step) => step.uses?.startsWith("actions/checkout@") && step.with?.["persist-credentials"] === false));
    assert.ok(jobSteps.every((step) => step["continue-on-error"] !== true));
    const clean = jobSteps.find((step) => step.name === "Verify clean plugin source at the artifact revision")!;
    assert.equal(normalize(clean.if), "${{ (github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true') && (github.event_name == 'push') }}");
    assert.match(clean.run!, /git rev-parse HEAD.*GITHUB_SHA/);
    assert.match(clean.run!, /git status --porcelain --untracked-files=all/);
    const order = ["bash ai-gateway/scripts/verify-generated-manifest.sh", "mise run test-ai-gateway-frontend", "mise run build-ai-gateway-plugin", "mise run validate-ai-gateway-plugin", "mise run test-ai-gateway-e2e", "mise run test-ai-gateway-command"];
    const script = `${commands("plugin-build")}\n`;
    let position = -1;
    for (const command of order) {
      const next = script.indexOf(command, position + 1);
      assert.ok(next > position, `${command} must run in order`);
      position = next;
    }
    assert.match(commands("plugin-build"), /git status --porcelain --untracked-files=all -- ai-gateway\)"/);
    const e2e = jobSteps.find((step) => step.run === "mise run test-ai-gateway-e2e")!;
    assert.equal(e2e.env?.GRAFANA_VERSION, undefined, "end-to-end tests use the Grafana image pinned in docker-compose.yaml");
    assert.match(
      readFileSync(resolve(root, "ai-gateway/docker-compose.yaml"), "utf8"),
      /grafana_version: \$\{GRAFANA_VERSION:-nightly@sha256:[0-9a-f]{64}\}/,
      "local development and end-to-end tests run a nightly pinned by digest",
    );
    assert.ok((e2e["timeout-minutes"] ?? 0) > 0, "end-to-end tests must time out");
    assert.doesNotMatch(readFileSync(resolve(root, "ai-gateway/scripts/e2e.sh"), "utf8"), /--with-deps/, "end-to-end tests use the runner's system packages");
    const build = jobSteps.find((step) => step.run === "mise run build-ai-gateway-plugin")!;
    assert.equal(build.env, undefined, "the build derives its source revision from the checkout");
    const caches = jobSteps.filter((step) => step.uses?.startsWith("actions/cache@"));
    assert.equal(caches.length, 2, "plugin validation caches pnpm and Playwright browsers directly");
    const browsers = caches.find((step) => step.with?.path === "~/.cache/ms-playwright")!;
    assert.ok(browsers, "plugin validation caches Playwright browsers");
    assert.equal(browsers.with?.key, "${{ runner.os }}-${{ runner.arch }}-playwright-${{ steps.playwright.outputs.version }}");
    assert.equal(browsers.with?.["restore-keys"], undefined, "browsers are restored only for the resolved Playwright version");
    assert.ok(jobSteps.indexOf(browsers) < jobSteps.indexOf(e2e), "browsers are restored before the end-to-end tests");
    const goCache = jobSteps.find((step) => step.uses === "./.github/actions/cache-go")!;
    assert.equal(goCache?.with?.["build-flavor"], "plugin", "plugin validation isolates its two-architecture build seed");
    const keep = jobSteps.at(-1)!;
    assert.match(keep.uses!, /^actions\/upload-artifact@[0-9a-f]{40}$/);
    assert.equal(normalize(keep.if), pushGuard);
    assert.equal(keep.with?.name, "gateway-candidate-${{ github.sha }}");
    assert.equal(keep.with?.path, "${{ runner.temp }}/plugin-candidate.tar");
    assert.equal(keep.with?.["retention-days"], 1);
    const archive = jobSteps.at(-2)!;
    assert.equal(normalize(archive.if), pushGuard);
    assert.equal(archive.run, 'tar -C ai-gateway/dist -cf "$RUNNER_TEMP/plugin-candidate.tar" .');
    assert.equal(keep.with?.["if-no-files-found"], "error");
  });

  it("runs full Gateway source tests independently and fails the existing plugin gate unless both workers succeed", () => {
    const gate = jobs["plugin-validation"]!;
    assert.equal(gate.name, "Validate AI Gateway plugin");
    assert.equal(gate.if, "${{ always() }}");
    assert.deepEqual(needs("plugin-validation"), ["plugin-build", "gateway-test"]);
    assert.notEqual(gate["continue-on-error"], true);
    assert.ok(steps("plugin-validation").every((step) => step["continue-on-error"] !== true));
    for (const worker of ["plugin-build", "gateway-test"]) {
      assert.deepEqual(needs(worker), ["changes"]);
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
    assert.deepEqual(Object.keys(jobs).sort(), [...source, "build-test", "lint", "plugin-validation", "plugin-build", "gateway-test", "changes", "direct-conformance-test", "gateway-conformance-test"].sort());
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
    const cache = cacheDocument.toJS() as { runs: { using: string; steps: Array<{ uses?: string; with?: { key: string; path: string; "restore-keys"?: string } }> } };
    assert.equal(cache.runs.using, "composite");
    const restores = cache.runs.steps.filter((step) => step.uses);
    assert.equal(restores.length, 2);
    assert.ok(restores.every((step) => /^actions\/cache\/restore@[0-9a-f]{40}$/.test(step.uses!)));
    assert.notEqual(restores[0]!.with!.path, restores[1]!.with!.path);
    assert.deepEqual(restores[0]!.with, {
      path: "${{ steps.paths.outputs.module-path }}",
      key: "${{ steps.paths.outputs.module-key }}",
    });
    assert.equal(restores[1]!.with?.["restore-keys"], "${{ steps.paths.outputs.build-prefix }}");
    assert.match(action, /hashFiles\('\*\*\/go.mod', '\*\*\/go.sum'\)/);
    assert.match(action, /module-key=\$scope-modules-v3-\$MODULE_INPUTS/);
    assert.match(action, /build-v3-\$BUILD_FLAVOR-/);
    assert.match(action, /date -u \+%G-W%V/);
    assert.doesNotMatch(action, /github\.(job|sha)|lookup-only/);

    const expectedFlavors: Record<string, string> = { race: "race", "plugin-build": "plugin" };
    for (const job of ["build-test", "lint", "race", "module-resolution", "parity-baseline", "integration-test", "direct-conformance-test", "gateway-conformance-test", "gateway-test", "plugin-build"]) {
      assert.deepEqual(needs(job), ["changes"], job);
      const jobSteps = steps(job);
      const cacheIndex = jobSteps.findIndex((step) => step.uses === "./.github/actions/cache-go");
      assert.ok(cacheIndex > jobSteps.findIndex((step) => step.uses?.startsWith("jdx/mise-action@")), job);
      assert.equal(jobSteps[cacheIndex]!.with?.["build-flavor"], expectedFlavors[job], job);
    }

    const main = "github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'grafana/ai-sdk'";
    const saves = Object.keys(jobs).flatMap((job) => steps(job).filter((step) => step.uses?.startsWith("actions/cache/save@")).map((step) => ({ job, step })));
    assert.deepEqual(saves.map(({ job, step }) => [job, step.with?.path]), [
      ["build-test", "${{ steps.go-cache.outputs.module-path }}"],
      ["build-test", "${{ steps.go-cache.outputs.build-path }}"],
      ["lint", "${{ runner.temp }}/golangci-lint"],
      ["race", "${{ steps.go-cache.outputs.build-path }}"],
      ["plugin-build", "${{ steps.go-cache.outputs.build-path }}"],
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
    for (const { job, step } of saves.filter(({ job }) => job !== "lint")) {
      const kind = step.with?.path === "${{ steps.go-cache.outputs.module-path }}" ? "module" : "build";
      const checked = ({
        "build-test": "mise run test-short",
        race: "mise run test-openai-chat-completions-adapter",
        "plugin-build": "mise run validate-ai-gateway-plugin",
      })[job];
      assert.match(step.uses!, /^actions\/cache\/save@[0-9a-f]{40}$/);
      assert.equal(step.if, `\${{ ${main} && steps.go-cache.outputs.${kind}-hit != 'true' }}`);
      assert.deepEqual(step.with, {
        key: `\${{ steps.go-cache.outputs.${kind}-key }}`,
        path: `\${{ steps.go-cache.outputs.${kind}-path }}`,
      });
      const jobSteps = steps(job);
      const producerIndex = jobSteps.findIndex((item) => item.run === checked);
      assert.ok(producerIndex >= 0 && jobSteps.indexOf(step) > producerIndex, job);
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
      race: "mise run test-openai-chat-completions-adapter",
      "module-resolution": "mise run test-ci-workflow",
      "parity-baseline": "mise run validate-parity-baseline",
      "gateway-conformance-test": "mise deps install --only test",
    };
    const consumers = Object.keys(jobs).filter((job) => steps(job).some((step) => step.uses === actionPath));
    assert.deepEqual(consumers, Object.keys(installs));
    for (const [job, install] of Object.entries(installs)) {
      const jobSteps = steps(job);
      const index = jobSteps.findIndex((step) => step.uses === actionPath);
      assert.ok(index > jobSteps.findIndex((step) => step.uses?.startsWith("jdx/mise-action@")), job);
      assert.ok(index < jobSteps.findIndex((step) => step.run?.split("\n", 1)[0] === install), job);
    }
    for (const job of ["integration-test", "plugin-build", "direct-conformance-test"]) {
      const producer = steps(job).find((step) => step.uses?.startsWith("actions/cache@") && step.with?.path === restore?.with?.path);
      assert.equal(producer?.with?.key, restore?.with?.key, job);
      assert.equal(producer?.with?.["restore-keys"], restore?.with?.["restore-keys"], job);
    }
    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    assert.match(mise.split("[deps.test]")[1]!.split(/\n\[/)[0]!, /run = "pnpm install --frozen-lockfile"/);
  });

  it("assigns shared conformance to direct and the unique harness checks to Gateway", () => {
    const direct = "direct-conformance-test";
    const gateway = "gateway-conformance-test";
    const sourcePath = "github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true'";
    const gatewayChecks = /\bbash scripts\/test-gateway-conformance-ci\.sh\b/;
    const checks = [
      [direct, /\bmise run test-conformance(?:\s|$)/, `\${{ ${sourcePath} }}`],
      [gateway, gatewayChecks, `\${{ (${sourcePath}) && !cancelled() && steps.gateway-test-deps.outcome == 'success' }}`],
    ] as const;
    for (const [owner, command, guard] of checks) {
      const owners = Object.keys(jobs).flatMap(job => Array.from(commands(job).matchAll(new RegExp(command, "g")), () => job));
      assert.deepEqual(owners, [owner], String(command));
      const step = steps(owner).find(step => command.test(step.run ?? ""))!;
      assert.equal(step.if, guard);
      assert.notEqual(step["continue-on-error"], true);
    }
    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    const directTask = mise.split("[tasks.test-conformance]")[1]!.split(/\n\[/)[0]!;
    assert.match(directTask, /^mise run typecheck-conformance$/m);
    assert.match(directTask, /^cd test\/conformance && .*\bgo test -tags conformance -v \.\/\.\.\.$/m);
    assert.doesNotMatch(commands(gateway), /\b(?:mise run (?:typecheck-conformance|test-conformance-gateway-harness)\b|pnpm --filter @ai-sdk\/conformance-tools typecheck\b|go test[^\n]*-tags conformance)/);
    const gatewaySteps = steps(gateway);
    const install = gatewaySteps.findIndex(step => step.id === "gateway-test-deps");
    assert.ok(install >= 0 && install < gatewaySteps.findIndex(step => gatewayChecks.test(step.run ?? "")));
    const runner = readFileSync(resolve(root, "scripts/test-gateway-conformance-ci.sh"), "utf8");
    assert.match(runner, /^phase harness pnpm --filter @ai-sdk\/conformance-tools test:gateway &/m);
    assert.match(runner, /^phase vertex mise run test-conformance-gateway-vertex &/m);
    assert.match(runner, /phase packaged-replay mise run test-conformance-gateway$/m);
  });

  it("fails conformance unless both independent jobs succeed", () => {
    const direct = "direct-conformance-test";
    const gateway = "gateway-conformance-test";
    assert.deepEqual(needs("conformance-test"), [direct, gateway]);
    for (const worker of [direct, gateway]) {
      assert.deepEqual(needs(worker), ["changes"]);
      assert.equal(jobs[worker]!.if, "${{ !cancelled() }}");
      assert.notEqual(jobs[worker]!["continue-on-error"], true);
    }
    const directRun = steps(direct).find(step => step.id === "conformance")!;
    const summary = steps(direct).find(step => step.name === "Conformance test summary")!;
    assert.match(directRun.run!, /echo "exit_code=\$\{PIPESTATUS\[0\]\}" >> "\$GITHUB_OUTPUT"/);
    assert.match(summary.if!, /always\(\) && steps\.conformance\.outcome != 'skipped'/);
    assert.notEqual(summary["continue-on-error"], true);
    assert.match(summary.run!, /^exit "\$\{\{ steps\.conformance\.outputs\.exit_code \}\}"$/m);

    const aggregate = "conformance-test";
    const gate = steps(aggregate)[0]!;
    assert.equal(gate.if, undefined);
    assert.notEqual(jobs[aggregate]!["continue-on-error"], true);
    assert.notEqual(gate["continue-on-error"], true);
    assert.deepEqual(gate.env, {
      DIRECT_RESULT: "${{ needs.direct-conformance-test.result }}",
      GATEWAY_RESULT: "${{ needs.gateway-conformance-test.result }}",
    });
    const results = ["success", "failure", "cancelled", "skipped", ""];
    for (const directResult of results) {
      for (const gatewayResult of results) {
        const result = spawnSync("bash", ["-c", gate.run!], {
          env: { ...process.env, DIRECT_RESULT: directResult, GATEWAY_RESULT: gatewayResult },
        });
        assert.ifError(result.error);
        assert.equal(result.status, directResult === "success" && gatewayResult === "success" ? 0 : 1, `${directResult}/${gatewayResult}`);
      }
    }
  });

  it("requires both offline freshness checks and one unfiltered replay", () => {
    const job = "gateway-conformance-test";
    const recorded = steps(job).find(step => step.id === "gateway-replay");
    assert.ok(recorded);
    const setup = steps(job).find(step => step.id === "gateway-test-deps");
    assert.ok(setup);
    assert.equal(setup.run, "mise deps install --only test");
    assert.notEqual(setup["continue-on-error"], true);
    assert.ok(steps(job).indexOf(setup) < steps(job).indexOf(recorded));
    assert.equal(recorded.if, "${{ (github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true') && !cancelled() && steps.gateway-test-deps.outcome == 'success' }}");
    assert.equal(recorded.run, "exec bash scripts/test-gateway-conformance-ci.sh");
    assert.equal(recorded["continue-on-error"], undefined);
    assert.equal(steps(job).find(step => step.uses?.startsWith("actions/checkout@"))?.with?.ref, undefined);
    assert.deepEqual(jobs[job]!.permissions, { contents: "read" });

    const runner = readFileSync(resolve(root, "scripts/test-gateway-conformance-ci.sh"), "utf8");
    const allCommands = [runner, ...Object.keys(jobs).map(commands)].join("\n");
    assert.equal(Array.from(allCommands.matchAll(/--lane inbound/g)).length, 1);
    assert.equal(Array.from(allCommands.matchAll(/CONFORMANCE_CHECK=1 pnpm --filter @ai-sdk\/conformance-tools generate/g)).length, 1);
    assert.match(runner, /^  unset SCENARIO ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN OPENAI_API_KEY OPENAI_COMPATIBLE_API_KEY$/m);
    assert.match(runner, /for profile in openai-chat anthropic-messages; do\n    CONFORMANCE_PROFILE="\$profile" CONFORMANCE_CHECK=1 pnpm --filter @ai-sdk\/conformance-tools generate \|\| return\n  done/);
    assert.doesNotMatch(runner, /install|mise run generate-conformance/);
    assert.match(runner, /mise run gateway-conformance -- --lane inbound --output "\$evidence" \|\| return/);
    assert.match(runner, /phase inbound-replay replay_inbound/);
    assert.match(runner, /^GOMAXPROCS=2 phase packaged-build /m);
    assert.match(runner, /^GOMAXPROCS=2 phase inbound-build /m);
    assert.doesNotMatch(runner, /--(?:row|scenario|backend|client|inbound-api)\b|secrets\.|record-conformance/);

    const upload = steps(job).find(step => step.with?.name === "gateway-inbound-platform-host");
    assert.equal(upload?.with?.path, "${{ steps.gateway-replay.outputs.evidence }}/");
    assert.match(upload?.if ?? "", /!cancelled\(\) && always\(\) && steps\.gateway-replay\.outputs\.evidence != ''/);
  });

  it("requires the separate Responses replay and evidence publication on ordinary candidates", () => {
    const job = steps("direct-conformance-test");
    const replay = job.find(step => step.id === "recorded-responses");
    const deps = job.find(step => step.id === "direct-test-deps");
    const direct = job.find(step => step.id === "conformance");
    const summary = job.find(step => step.name === "Conformance test summary");
    assert.ok(replay && deps && direct && summary);
    assert.equal(deps.run, "mise deps install --only test");
    assert.equal(deps.if, direct.if);
    assert.match(direct.run!, /tee "\$RUNNER_TEMP\/conformance-output\.txt"/);
    assert.match(summary.run!, /log="\$RUNNER_TEMP\/conformance-output\.txt"/);
    assert.equal(replay.if, "${{ (github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true') && !cancelled() && steps.direct-test-deps.outcome == 'success' }}");
    assert.ok(job.indexOf(deps) < job.indexOf(direct) && job.indexOf(direct) < job.indexOf(summary) && job.indexOf(summary) < job.indexOf(replay));
    assert.equal(replay["continue-on-error"], undefined);
    assert.ok((replay["timeout-minutes"] ?? 0) > 0);
    assert.equal(replay.run, 'evidence="$RUNNER_TEMP/recorded-responses-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"\nmkdir "$evidence"\nexec node --import tsx gateway-responses-ci.mts "$evidence/evidence.json"\n');
    const upload = job[job.indexOf(replay) + 1];
    assert.ok(upload?.uses?.startsWith("actions/upload-artifact@"));
    assert.equal(upload.if, replay.if);
    assert.equal(upload["continue-on-error"], undefined);
    assert.deepEqual(upload.with, {
      name: "gateway-recorded-responses-${{ github.sha }}-${{ github.run_attempt }}",
      path: "${{ runner.temp }}/recorded-responses-${{ github.run_id }}-${{ github.run_attempt }}/evidence.json",
      "if-no-files-found": "error",
      "retention-days": 14,
    });
    assert.equal(Object.values(jobs).flatMap(job => job.steps ?? []).filter(step => step.run?.includes("gateway-responses-ci.mts")).length, 1);
  });

  it("propagates check and replay failures and rejects missing or multiple reports", () => {
    const script = readFileSync(resolve(root, "scripts/test-gateway-conformance-ci.sh"), "utf8");
    const stubs = `build_phase() {
  [[ "$GOMAXPROCS" == 2 ]] || return 99
  touch "$RUNNER_TEMP/$1-started"
  for ((i=0; i<100; i++)); do
    if [[ -e "$RUNNER_TEMP/$2-started" ]]; then touch "$RUNNER_TEMP/$1-done"; return; fi
    sleep 0.02
  done
  return 99
}
pnpm() {
  if [[ "$*" == '--filter @ai-sdk/conformance-tools exec tsx gateway-inbound.mts '* ]]; then
    printf '%s\\n' "$6" > "$RUNNER_TEMP/prebuilt-dir"
    build_phase inbound packaged
    return
  fi
  if [[ "$*" == '--filter @ai-sdk/conformance-tools test:gateway' ]]; then
    [[ -e "$RUNNER_TEMP/vertex-done" ]] || return 99
    touch "$RUNNER_TEMP/harness-done"
    return
  fi
  [[ -e "$RUNNER_TEMP/harness-done" && "$*" == '--filter @ai-sdk/conformance-tools generate' ]] || return 99
  [[ "$CONFORMANCE_CHECK:${"$"}{SCENARIO+x}:${"$"}{ANTHROPIC_API_KEY+x}:${"$"}{ANTHROPIC_AUTH_TOKEN+x}:${"$"}{OPENAI_API_KEY+x}:${"$"}{OPENAI_COMPATIBLE_API_KEY+x}" == 1::::: ]] || return 99
  printf '%s\\n' "$CONFORMANCE_PROFILE" >> "$RUNNER_TEMP/trace"
  case "$CONFORMANCE_PROFILE" in
    openai-chat) return "$CHAT_EXIT";;
    anthropic-messages) return "$MESSAGES_EXIT";;
    *) return 99;;
  esac
}
mise() {
  case "$*" in
    'run build-ai-gateway-conformance-plugin') build_phase packaged inbound; return;;
    'run test-conformance-gateway-vertex')
      [[ -e "$RUNNER_TEMP/packaged-done" && -e "$RUNNER_TEMP/inbound-done" ]] || return 99
      touch "$RUNNER_TEMP/vertex-done"; return;;
    'run test-conformance-gateway') [[ -e "$RUNNER_TEMP/harness-done" ]]; return;;
  esac
  [[ "$GATEWAY_INBOUND_BINARIES" == "$(< "$RUNNER_TEMP/prebuilt-dir")" ]] || return 99
  [[ "$*" == "run gateway-conformance -- --lane inbound --output $7" ]] || return 99
  echo replay >> "$RUNNER_TEMP/trace"
  if [[ "$REPLAY_EXIT" != 0 ]]; then return "$REPLAY_EXIT"; fi
  mkdir "$7/conformance-test"
  case "$REPORT" in
    empty) : > "$7/conformance-test/report.json";;
    full|multiple) echo '{}' > "$7/conformance-test/report.json";;
  esac
  if [[ "$REPORT" == multiple ]]; then
    mkdir "$7/conformance-extra"
    echo '{}' > "$7/conformance-extra/report.json"
  fi
}
`;
    for (const [chat, messages, replay, report, exit] of [
      [7, 0, 0, "full", 7], [0, 9, 0, "full", 9], [0, 0, 8, "full", 8],
      [0, 0, 0, "missing", 1], [0, 0, 0, "empty", 1], [0, 0, 0, "multiple", 1], [0, 0, 0, "full", 0],
    ] as const) {
      const dir = mkdtempSync(join(tmpdir(), "recorded-inbound-ci-"));
      try {
        const output = join(dir, "step-output");
        const result = spawnSync("bash", ["--noprofile", "--norc", "-eo", "pipefail", "-c", stubs + script], {
          env: { ...process.env, RUNNER_TEMP: dir, GITHUB_OUTPUT: output, GITHUB_STEP_SUMMARY: join(dir, "summary"), SCENARIO: "should-not-filter",
            ANTHROPIC_API_KEY: "dummy-must-be-unset", ANTHROPIC_AUTH_TOKEN: "dummy-must-be-unset", OPENAI_API_KEY: "dummy-must-be-unset",
            OPENAI_COMPATIBLE_API_KEY: "dummy-must-be-unset", CHAT_EXIT: String(chat), MESSAGES_EXIT: String(messages), REPLAY_EXIT: String(replay), REPORT: report },
          encoding: "utf8",
        });
        assert.ifError(result.error);
        assert.equal(result.status, exit, result.stderr);
        const trace = ["openai-chat", ...(chat === 0 ? ["anthropic-messages"] : []), ...(chat === 0 && messages === 0 ? ["replay"] : [])];
        assert.deepEqual(readFileSync(join(dir, "trace"), "utf8").trim().split("\n"), trace);
        if (chat !== 0 || messages !== 0) assert.equal(existsSync(output), false);
        else {
          const evidence = readFileSync(output, "utf8").trim().slice("evidence=".length);
          assert.equal(relative(dir, evidence).startsWith("recorded-inbound-"), true);
          assert.equal(existsSync(evidence), true);
        }
        assert.equal(result.stdout.includes("did not produce exactly one nonempty report"), exit === 1);
        if (exit === 1) assert.match(result.stdout, /\| inbound-replay \| \d+ \| 1 \|/);
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    }
  });

  it("waits for replay cleanup and publishes phase output on cancellation", { timeout: 10_000 }, async t => {
    const directory = mkdtempSync(join(tmpdir(), "gateway-ci-cancel-"));
    t.after(() => rmSync(directory, { recursive: true, force: true }));
    const runner = readFileSync(resolve(root, "scripts/test-gateway-conformance-ci.sh"), "utf8");
    const replay = `
      const fs = require('node:fs');
      const path = name => require('node:path').join(process.env.RUNNER_TEMP, name);
      process.on('SIGTERM', () => setTimeout(() => {
        fs.writeFileSync(path('cleaned'), 'yes');
        process.exit(0);
      }, 750));
      fs.writeFileSync(path('ready'), 'yes');
      setInterval(() => {}, 1000);
    `;
    const stubs = `pnpm() { echo 'harness output'; }
  mise() {
    if [[ "$*" == 'run test-conformance-gateway' ]]; then "$NODE_BIN" -e "$REPLAY_SCRIPT"; fi
  }
  `;
    const launcher = steps("gateway-conformance-test").find(step => step.id === "gateway-replay")!.run!;
    const child = spawn("bash", ["-c", launcher.replace("scripts/test-gateway-conformance-ci.sh", '-c "$RUNNER_SCRIPT"')], {
      env: { ...process.env, NODE_BIN: process.execPath, REPLAY_SCRIPT: replay, RUNNER_SCRIPT: stubs + runner,
        RUNNER_TEMP: directory, GITHUB_OUTPUT: join(directory, "outputs"), GITHUB_STEP_SUMMARY: join(directory, "summary") },
    });
    t.after(() => child.kill("SIGTERM"));
    const exit = once(child, "close");
    let output = "";
    for (const stream of [child.stdout, child.stderr]) stream.on("data", chunk => { output += chunk.toString(); });
    for (let i = 0; i < 100 && !existsSync(join(directory, "ready")); i++) await delay(20);
    assert.ok(existsSync(join(directory, "ready")), output);
    child.kill("SIGTERM");
    assert.deepEqual(await exit, [130, null], output);
    assert.equal(readFileSync(join(directory, "cleaned"), "utf8"), "yes");
    assert.match(output, /harness output/);
    assert.match(output, /\| packaged-replay \| — \| interrupted \|/);
  });

  it("runs both official Chat Completions client suites exactly once in the required race job", () => {
    const command = "mise run test-openai-chat-completions-adapter";
    const callers = Object.keys(jobs).flatMap((job) => steps(job).filter((step) => step.run === command).map((step) => ({ job, step })));
    assert.deepEqual(callers.map(({ job }) => job), ["race"]);
    const contract = callers[0]!.step;
    assert.equal(contract.if, "${{ github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true' }}");
    assert.notEqual(jobs.race?.["continue-on-error"], true);
    assert.notEqual(contract["continue-on-error"], true);
    assert.equal(contract.env?.GOFLAGS, undefined);
    for (const [job, task] of [["build-test", "test-short"], ["race", "test-race"], ["gateway-test", "test-ai-gateway"]]) {
      const other = steps(job!).find((step) => step.run === `mise run ${task}`);
      assert.equal(other?.env?.GOFLAGS, "-tags=ci_separate_chat_completions_contract", job);
      assert.notEqual(other?.["continue-on-error"], true);
    }

    const mise = readFileSync(resolve(root, "mise.toml"), "utf8");
    const task = mise.split("[tasks.test-openai-chat-completions-adapter]")[1]!.split(/\n\[/)[0]!;
    assert.match(task, /AI_SDK_CHAT_CONTRACT_BIN_DIR=\$\(mktemp -d\)/);
    assert.match(task, /build-command-contract.sh[\s\S]*go test -v -race -count=1 \.\/test\/openai-chat-completions-adapter/);
    assert.match(task, /pnpm --filter @ai-sdk\/openai-chat-completions-adapter-contract test\b/);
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
  const guard = "github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true'";
  const workers = ["build-test", "lint", "race", "module-resolution", "parity-baseline", "integration-test", "plugin-build", "gateway-test", "direct-conformance-test", "gateway-conformance-test"];

  it("only bypasses heavy steps for an explicitly successful docs-only PR classification", () => {
    for (const worker of workers) {
      const job = jobs[worker]!;
      assert.deepEqual(needs(worker), ["changes"]);
      assert.equal(job.if, "${{ !cancelled() }}");
      assert.notEqual(job["continue-on-error"], true);
      assert.equal(steps(worker)[0]?.name, "Report documentation-only selection");
      for (const step of steps(worker)) {
        if (step.name === "Report documentation-only selection") {
          assert.equal(step.if, "${{ github.event_name == 'pull_request' && needs.changes.result == 'success' && needs.changes.outputs.docs_only == 'true' }}");
          assert.ok(step.run?.startsWith("echo "));
        } else if (["Plugin test host suites", "Archive candidate plugin package", "Keep candidate plugin package"].includes(step.name ?? "")) {
          assert.equal(normalize(step.if), pushGuard);
        } else if (!step.uses?.startsWith("actions/cache/save@")) {
          assert.ok(step.if?.includes(guard), `${worker}: ${step.name ?? step.uses} lacks fail-closed guard`);
        }
      }
    }
    const expression = guard.replaceAll("github.event_name", "event").replaceAll("needs.changes.result", "result").replaceAll("needs.changes.outputs.docs_only", "output");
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
