import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { parseAllDocuments, parseDocument } from "yaml";

const root = resolve(import.meta.dirname, "../../..");
const document = parseDocument(readFileSync(resolve(root, ".github/workflows/ci.yml"), "utf8"));
assert.deepEqual(document.errors, []);
const workflow = document.toJS() as { concurrency: { group: string; "cancel-in-progress": string }; on: { push: { branches: string[]; tags?: string[] }; pull_request: unknown; merge_group: unknown }; jobs: Record<string, { name?: string; if?: string; needs?: string | string[]; permissions?: Record<string, string>; concurrency?: unknown; secrets?: unknown; uses?: string; with?: Record<string, unknown>; "continue-on-error"?: boolean; steps?: Array<{ name?: string; id?: string; shell?: string; if?: string; run?: string; uses?: string; env?: Record<string, string>; with?: Record<string, unknown>; "continue-on-error"?: boolean; "timeout-minutes"?: number }> }> };
const jobs = workflow.jobs;
const source = ["ci", "race", "docs-lint", "module-resolution", "parity-baseline", "integration-test", "conformance-test"];
const pushGuard = "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'grafana/ai-sdk' }}";
const publishFile = "publish-ai-gateway-dev.yml";
const sharedCD = /^grafana\/plugin-ci-workflows\/\.github\/workflows\/cd\.yml@ci-cd-workflows\/v\d+\.\d+\.\d+$/;
const publishDocument = parseDocument(readFileSync(resolve(root, ".github/workflows", publishFile), "utf8"));
assert.deepEqual(publishDocument.errors, []);
const publishing = publishDocument.toJS() as { on: unknown; permissions: unknown; concurrency: unknown; jobs: typeof jobs };
const promoteFile = "publish-ai-gateway-ops.yml";
const promoteDocument = parseDocument(readFileSync(resolve(root, ".github/workflows", promoteFile), "utf8"));
assert.deepEqual(promoteDocument.errors, []);
const promoting = promoteDocument.toJS() as typeof publishing;
const updaterImage = "us-docker.pkg.dev/grafanalabs-global/docker-deployment-tools-prod/updater";
const versionsFile = "ksonnet/environments/appplugins/grafana-aigateway-app/versions.libsonnet";
const runPin = (script: string, env: Record<string, string>) => {
  const stub = mkdtempSync(join(tmpdir(), "pin-"));
  try {
    writeFileSync(join(stub, "docker"), `#!/usr/bin/env bash\nprintf '%s\\0' "$@" > "${stub}/args"\nprintf '%s' "$GITHUB_TOKEN" > "${stub}/token"\n`);
    writeFileSync(join(stub, "gh"), `#!/usr/bin/env bash\nprintf '%s\\0' "$GH_TOKEN" "$@" > "${stub}/gh-args"\n[ -n "$STUB_HEAD" ] || exit 1\nprintf '%s\\n' "$STUB_HEAD"\n`);
    chmodSync(join(stub, "docker"), 0o755);
    chmodSync(join(stub, "gh"), 0o755);
    const result = spawnSync("bash", ["-c", script], {
      env: {
        ...process.env,
        PATH: `${stub}:${process.env.PATH}`,
        GITHUB_TOKEN: "test-token",
        GITHUB_SERVER_URL: "https://github.com",
        GITHUB_REPOSITORY: "grafana/ai-sdk",
        GITHUB_RUN_ID: "42",
        ...env,
      },
    });
    const called = existsSync(join(stub, "args"));
    const args = called ? readFileSync(join(stub, "args"), "utf8").split("\0").slice(0, -1) : undefined;
    const config = args?.find((arg) => arg.startsWith("CONFIG_JSON="));
    return {
      status: result.status,
      stdout: result.stdout.toString(),
      headLookup: existsSync(join(stub, "gh-args")) ? readFileSync(join(stub, "gh-args"), "utf8").split("\0").slice(0, -1) : undefined,
      args,
      configArg: config,
      config: config === undefined ? undefined : JSON.parse(config.slice("CONFIG_JSON=".length)) as unknown,
      token: called ? readFileSync(join(stub, "token"), "utf8") : undefined,
    };
  } finally {
    rmSync(stub, { recursive: true, force: true });
  }
};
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
    const order = ["generate:kinds", "mise run test-ai-gateway-frontend", "mise run build-ai-gateway-plugin", "mise run validate-ai-gateway-plugin", "mise run test-ai-gateway-e2e", "mise run test-ai-gateway-command"];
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

  it("publishes to the dev catalog only after source CI for canonical main pushes", () => {
    assert.deepEqual(publishing.on, { push: { branches: ["main"] } });
    assert.deepEqual(publishing.permissions, {});
    assert.deepEqual(publishing.concurrency, { group: "ai-gateway-dev-publish", "cancel-in-progress": false });
    assert.deepEqual(Object.keys(publishing.jobs).sort(), ["publish", "source-ci", "update-plugin-version"]);

    const gate = publishing.jobs["source-ci"]!;
    assert.equal(gate.if, "${{ github.repository == 'grafana/ai-sdk' }}");
    assert.deepEqual(gate.permissions, { contents: "read", actions: "read", checks: "read" });
    assert.ok(gate.steps!.some((step) => step.uses?.startsWith("actions/checkout@") && step.with?.["persist-credentials"] === false));
    assert.ok(gate.steps!.every((step) => step["continue-on-error"] !== true));
    const wait = gate.steps!.at(-1)!;
    assert.equal(wait.run, "node release/tooling/gateway-publication-gate.mjs");
    assert.deepEqual(wait.env, { GH_READ_TOKEN: "${{ github.token }}" });
    assert.equal(jobs["plugin-validation"]!.name, "Validate AI Gateway plugin", "the gate requires plugin validation by its job name");

    const job = publishing.jobs.publish!;
    assert.deepEqual(job.needs, "source-ci");
    assert.equal(job.if, undefined, "publication must not run when the gate fails or is skipped");
    assert.match(job.uses ?? "", sharedCD, "pin the shared workflow to a release tag");
    assert.equal(job.steps, undefined);
    assert.equal(job.secrets, undefined, "the shared workflow reads its credentials through OIDC");
    assert.notEqual(job["continue-on-error"], true);
    assert.deepEqual(job.permissions, { contents: "write", "id-token": "write", attestations: "write", "pull-requests": "read" });
    const lintVersion = /^golangci-lint = "([^"]+)"$/m.exec(readFileSync(resolve(root, "mise.toml"), "utf8"))?.[1];
    assert.ok(lintVersion, "missing golangci-lint pin");
    assert.deepEqual(job.with, {
      branch: "${{ github.sha }}",
      environment: "dev",
      scopes: "grafana_cloud",
      "plugin-directory": "ai-gateway",
      "plugin-version-suffix": "${{ github.sha }}",
      "backend-build-target": "buildPlugin",
      "golangci-lint-version": lintVersion,
      "run-plugin-validator": true,
      "run-playwright": false,
      "trigger-argo": false,
    });
    assert.match(readFileSync(resolve(root, "ai-gateway/Magefile.go"), "utf8"), /^func BuildPlugin\(\) error \{$/m);
    const packageManager = (path: string) => (JSON.parse(readFileSync(resolve(root, path), "utf8")) as { packageManager?: string }).packageManager;
    assert.ok(packageManager("package.json"), "missing root packageManager");
    assert.equal(packageManager("ai-gateway/package.json"), packageManager("package.json"), "the shared workflow installs pnpm from the plugin package.json");

    for (const name of Object.keys(jobs)) {
      assert.equal(jobs[name]!.uses, undefined, `${name}: publication must not lengthen or cancel the required CI run`);
    }
    const workflows = resolve(root, ".github/workflows");
    for (const file of readdirSync(workflows).filter((name) => name !== publishFile && name !== promoteFile)) {
      assert.doesNotMatch(readFileSync(resolve(workflows, file), "utf8"), /plugin-ci-workflows/, `${file} must not publish the plugin`);
    }
  });

  it("pins exactly the published version in both dev waves after a successful publication", () => {
    const job = publishing.jobs["update-plugin-version"]!;
    assert.equal(job.needs, "publish");
    assert.equal(job.if, "${{ github.repository == 'grafana/ai-sdk' }}", "no status function, so a failed or skipped publish skips the pin");
    assert.deepEqual(job.permissions, { contents: "read", "id-token": "write" });
    assert.equal(job.uses, undefined);
    assert.equal(job.secrets, undefined);
    const pinSteps = job.steps!;
    assert.ok(pinSteps.every((step) => step["continue-on-error"] !== true && step.if === undefined));
    assert.deepEqual(pinSteps.map((step) => step.uses?.replace(/@[0-9a-f]{40}$/, "")), [
      "grafana/shared-workflows/actions/login-to-gar",
      "grafana/shared-workflows/actions/create-github-app-token",
      undefined,
    ], "pin shared actions by commit SHA");
    assert.deepEqual(pinSteps[1]!.with, { github_app: "updater-for-ci", permission_set: "deploy" });
    const pin = pinSteps[2]!;
    assert.deepEqual(pin.env, {
      GITHUB_TOKEN: "${{ steps.generate-token.outputs.token }}",
      GH_TOKEN: "${{ github.token }}",
      PLUGIN_VERSION: "${{ fromJSON(needs.publish.outputs.plugin).version }}",
    });
    assert.doesNotMatch(pin.run!, /\$\{\{/, "pass expressions through env");

    const sha = "0123456789abcdef0123456789abcdef01234567";
    const newer = "fedcba9876543210fedcba9876543210fedcba98";
    const run = (version: string, head: string | null = sha) =>
      runPin(pin.run!, { GH_TOKEN: "read-token", STUB_HEAD: head ?? "", PLUGIN_VERSION: version, GITHUB_SHA: sha });

    const version = `0.1.0-alpha.1+${sha}`;
    const published = run(version);
    assert.equal(published.status, 0);
    assert.deepEqual(published.headLookup, ["read-token", "api", "repos/grafana/ai-sdk/git/ref/heads/main", "--jq", ".object.sha"]);
    assert.equal(published.token, "test-token");
    assert.deepEqual(published.args, ["run", "--rm", "-e", "GITHUB_TOKEN", "-e", published.configArg, updaterImage]);
    assert.deepEqual(published.config, {
      pull_request_branch_prefix: "auto-merge/updater/grafana-aigateway-app/dev",
      pull_request_enabled: true,
      pull_request_existing_strategy: "replace",
      pull_request_message: "Created by https://github.com/grafana/ai-sdk/actions/runs/42. This PR will auto-merge once CI has passed.",
      update_jsonnet_attribute_configs: [
        { file_path: versionsFile, jsonnet_key: "dev0", jsonnet_value: version },
        { file_path: versionsFile, jsonnet_key: "dev1", jsonnet_value: version },
      ],
    });

    for (const mismatch of ["", `+${sha}`, "0.1.0-alpha.1", `0.1.0-alpha.1+${"f".repeat(40)}`, `${version}-dirty`]) {
      const refused = run(mismatch);
      assert.notEqual(refused.status, 0, mismatch);
      assert.equal(refused.args, undefined, `${mismatch}: must not request a pin`);
    }

    const retriedAfterNewerPin = run(version, newer);
    assert.equal(retriedAfterNewerPin.status, 0, "a superseded commit is expected, not a failure");
    assert.equal(retriedAfterNewerPin.args, undefined, "a superseded commit must not replace a newer pin");
    assert.match(retriedAfterNewerPin.stdout, new RegExp(`^::notice::.*${newer}`, "m"));

    for (const head of [null, "not-a-sha"]) {
      const unknown = run(version, head);
      assert.notEqual(unknown.status, 0, `${head}`);
      assert.equal(unknown.args, undefined, `${head}: must not pin without knowing the head of main`);
    }
  });

  it("promotes only a dev-published main commit to the ops catalog on manual dispatch", () => {
    assert.deepEqual(promoting.on, {
      workflow_dispatch: {
        inputs: {
          commit: {
            description: "Full SHA of the main commit to promote; its dev publication must have succeeded",
            required: true,
            type: "string",
          },
        },
      },
    });
    assert.deepEqual(promoting.permissions, {});
    assert.deepEqual(promoting.concurrency, { group: "ai-gateway-ops-publish", "cancel-in-progress": false });
    assert.deepEqual(Object.keys(promoting.jobs).sort(), ["publish", "source-ci", "update-plugin-version"]);

    const gate = promoting.jobs["source-ci"]!;
    const devGate = publishing.jobs["source-ci"]!;
    assert.equal(gate.if, "${{ github.repository == 'grafana/ai-sdk' && github.ref == 'refs/heads/main' }}");
    assert.deepEqual(gate.permissions, devGate.permissions);
    assert.deepEqual(gate.steps!.slice(0, -1), devGate.steps!.slice(0, -1), "run the same locked gate tooling as dev");
    assert.ok(gate.steps!.every((step) => step["continue-on-error"] !== true));
    const check = gate.steps!.at(-1)!;
    assert.equal(check.run, devGate.steps!.at(-1)!.run);
    assert.deepEqual(check.env, { GH_READ_TOKEN: "${{ github.token }}", GATEWAY_PROMOTED_COMMIT: "${{ inputs.commit }}" });
    const gateScript = readFileSync(resolve(root, "release/tooling/gateway-publication-gate.mjs"), "utf8");
    assert.ok(gateScript.includes(`'${publishFile}'`), "the gate reads the dev publication workflow");
    assert.ok(gateScript.includes(`'${publishing.jobs.publish!.name} / Publish to catalog (dev)'`), "the gate requires the dev catalog job by its name");

    const job = promoting.jobs.publish!;
    const dev = publishing.jobs.publish!;
    assert.equal(job.needs, "source-ci");
    assert.equal(job.if, undefined, "publication must not run when the gate fails or is skipped");
    assert.equal(job.uses, dev.uses, "use the same pinned shared workflow as dev");
    assert.equal(job.steps, undefined);
    assert.equal(job.secrets, undefined);
    assert.notEqual(job["continue-on-error"], true);
    assert.deepEqual(job.permissions, dev.permissions);
    assert.deepEqual(job.with, {
      ...dev.with,
      branch: "${{ inputs.commit }}",
      environment: "ops",
      "plugin-version-suffix": "${{ inputs.commit }}",
    }, "rebuild the promoted commit with the dev settings, so ops gets the version dev published");
  });

  it("requests a reviewed ops pin for exactly the promoted version", () => {
    const job = promoting.jobs["update-plugin-version"]!;
    const dev = publishing.jobs["update-plugin-version"]!;
    assert.equal(job.needs, "publish");
    assert.equal(job.if, "${{ github.repository == 'grafana/ai-sdk' }}", "no status function, so a failed or skipped publish skips the pin");
    assert.deepEqual(job.permissions, dev.permissions);
    assert.equal(job.uses, undefined);
    assert.equal(job.secrets, undefined);
    const pinSteps = job.steps!;
    assert.ok(pinSteps.every((step) => step["continue-on-error"] !== true && step.if === undefined));
    assert.equal(pinSteps.length, 3);
    assert.deepEqual(pinSteps.slice(0, 2), dev.steps!.slice(0, 2), "reuse the dev updater authentication");
    const pin = pinSteps[2]!;
    assert.deepEqual(pin.env, {
      GITHUB_TOKEN: "${{ steps.generate-token.outputs.token }}",
      PROMOTED_COMMIT: "${{ inputs.commit }}",
      PLUGIN_VERSION: "${{ fromJSON(needs.publish.outputs.plugin).version }}",
    });
    assert.doesNotMatch(pin.run!, /\$\{\{/, "pass expressions through env");

    const sha = "0123456789abcdef0123456789abcdef01234567";
    const run = (version: string, commit = sha) =>
      runPin(pin.run!, { PLUGIN_VERSION: version, PROMOTED_COMMIT: commit, GITHUB_SHA: "f".repeat(40), STUB_HEAD: "f".repeat(40) });

    const version = `0.1.0-alpha.1+${sha}`;
    const promoted = run(version);
    assert.equal(promoted.status, 0);
    assert.equal(promoted.headLookup, undefined, "ops may pin any promoted commit, including an older one");
    assert.equal(promoted.token, "test-token");
    assert.deepEqual(promoted.args, ["run", "--rm", "-e", "GITHUB_TOKEN", "-e", promoted.configArg, updaterImage]);
    assert.deepEqual(promoted.config, {
      pull_request_branch_prefix: "updater/grafana-aigateway-app/ops",
      pull_request_enabled: true,
      pull_request_existing_strategy: "replace",
      pull_request_message: `Created by https://github.com/grafana/ai-sdk/actions/runs/42. It promotes ${sha}, already published to dev, to ops. It does not auto-merge: review before merging.`,
      update_jsonnet_attribute_configs: [{
        file_path: versionsFile,
        jsonnet_key: "ops",
        jsonnet_value: version,
      }],
    });
    assert.doesNotMatch(pin.run!, /auto-merge\//, "ops pins need human review");

    for (const mismatch of ["", `+${sha}`, "0.1.0-alpha.1", `0.1.0-alpha.1+${"f".repeat(40)}`, `${version}-dirty`]) {
      const refused = run(mismatch);
      assert.notEqual(refused.status, 0, mismatch);
      assert.equal(refused.args, undefined, `${mismatch}: must not request a pin`);
    }
    for (const commit of ["", "main", sha.slice(0, 7)]) {
      const refused = run(`0.1.0-alpha.1+${commit}`, commit);
      assert.notEqual(refused.status, 0, commit);
      assert.equal(refused.args, undefined, `${commit}: must not request a pin`);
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

  it("requires both offline freshness checks and one unfiltered replay", () => {
    const job = "gateway-conformance-test";
    const recorded = steps(job).find(step => step.id === "recorded-inbound");
    assert.ok(recorded);
    const setup = steps(job).find(step => step.id === "gateway-test-deps");
    assert.ok(setup);
    assert.equal(setup.run, "mise deps install --only test");
    assert.notEqual(setup["continue-on-error"], true);
    assert.ok(steps(job).indexOf(setup) < steps(job).indexOf(recorded));
    assert.equal(recorded.if, "${{ (github.event_name != 'pull_request' || needs.changes.result != 'success' || needs.changes.outputs.docs_only != 'true') && !cancelled() && steps.gateway-test-deps.outcome == 'success' }}");
    assert.equal(recorded.shell, "bash");
    assert.equal(recorded["continue-on-error"], undefined);
    assert.equal(steps(job).find(step => step.uses?.startsWith("actions/checkout@"))?.with?.ref, undefined);
    assert.deepEqual(jobs[job]!.permissions, { contents: "read" });
    assert.notEqual(jobs[job]!["continue-on-error"], true);
    assert.deepEqual(needs("conformance-test"), ["direct-conformance-test", job]);
    assert.match(commands("conformance-test"), /test "\$GATEWAY_RESULT" = success/);

    const allCommands = Object.keys(jobs).map(commands).join("\n");
    assert.equal(Array.from(allCommands.matchAll(/--lane inbound/g)).length, 1);
    assert.equal(Array.from(allCommands.matchAll(/CONFORMANCE_CHECK=1 pnpm --filter @ai-sdk\/conformance-tools generate/g)).length, 1);
    assert.match(recorded.run!, /^unset SCENARIO ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN OPENAI_API_KEY OPENAI_COMPATIBLE_API_KEY\n/);
    assert.match(recorded.run!, /for profile in openai-chat anthropic-messages; do\n  CONFORMANCE_PROFILE="\$profile" CONFORMANCE_CHECK=1 pnpm --filter @ai-sdk\/conformance-tools generate\ndone\n/);
    assert.doesNotMatch(recorded.run!, /install|mise run generate-conformance/);
    assert.match(recorded.run!, /mise run gateway-conformance -- --lane inbound --output "\$evidence"\n/);
    assert.doesNotMatch(recorded.run!, /--(?:row|scenario|backend|client|inbound-api)\b|secrets\.|record-conformance/);

    const upload = steps(job).find(step => step.with?.name === "gateway-inbound-platform-host");
    assert.equal(upload?.with?.path, "${{ steps.recorded-inbound.outputs.evidence }}/");
    assert.match(upload?.if ?? "", /!cancelled\(\) && steps\.recorded-inbound\.outputs\.evidence != ''/);
  });

  it("propagates check and replay failures and rejects missing or multiple reports", () => {
    const script = steps("gateway-conformance-test").find(step => step.id === "recorded-inbound")!.run!;
    const stubs = `pnpm() {
  [[ "$*" == '--filter @ai-sdk/conformance-tools generate' ]] || return 99
  [[ "$CONFORMANCE_CHECK:${"$"}{SCENARIO+x}:${"$"}{ANTHROPIC_API_KEY+x}:${"$"}{ANTHROPIC_AUTH_TOKEN+x}:${"$"}{OPENAI_API_KEY+x}:${"$"}{OPENAI_COMPATIBLE_API_KEY+x}" == 1::::: ]] || return 99
  printf '%s\\n' "$CONFORMANCE_PROFILE" >> "$RUNNER_TEMP/trace"
  case "$CONFORMANCE_PROFILE" in
    openai-chat) return "$CHAT_EXIT";;
    anthropic-messages) return "$MESSAGES_EXIT";;
    *) return 99;;
  esac
}
mise() {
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
          env: { ...process.env, RUNNER_TEMP: dir, GITHUB_OUTPUT: output, SCENARIO: "should-not-filter",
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
        assert.equal(result.stderr.includes("did not produce exactly one nonempty report"), exit === 1);
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    }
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
    const build = readFileSync(resolve(root, "ai-gateway/scripts/build-command-contract.sh"), "utf8");
    assert.match(build, /export GOWORK=off/);
    assert.deepEqual(build.match(/^go build .*$/gm), [
      'go build -race -mod=readonly -o "$output/gateway" ./pkg',
      'go build -race -mod=readonly -o "$output/plugin-host" ./test/platformhost/cmd/plugin-host',
    ]);
    for (const file of ["command_test.go", "catalog_test.go"]) {
      const goContract = readFileSync(resolve(root, "ai-gateway/test/openai-chat-completions-adapter", file), "utf8");
      assert.match(goContract, /^\/\/go:build !ci_separate_chat_completions_contract/);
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
    assert.ok(others.includes("release-please.yml") && others.includes(publishFile) && others.includes(promoteFile));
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
