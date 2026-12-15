import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { parse } from "yaml";

const repository = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");

test("gateway CI blocks the required conformance check without gating the plugin package", () => {
  const workflow = parse(readFileSync(resolve(repository, ".github/workflows/ci.yml"), "utf8"));
  const job = workflow.jobs["gateway-conformance-test"];
  assert.equal(job.name, "Gateway conformance");
  assert.equal(job["continue-on-error"], undefined);
  assert.deepEqual(job.needs, ["changes", "plugin-package"]);
  const mise = job.steps.find((step: { uses?: string }) => step.uses?.startsWith("jdx/mise-action@"));
  assert.equal(mise?.with?.cache, true);
  const vertex = workflow.jobs["direct-conformance-test"].steps.find((step: { run?: string }) => step.run === "mise run test-conformance-gateway-vertex");
  assert.equal(vertex?.name, "Vertex Gateway fixture replay");
  const vertexTask = readFileSync(resolve(repository, "mise.toml"), "utf8").split("[tasks.test-conformance-gateway-vertex]")[1]?.split(/\n\[/)[0];
  assert.match(vertexTask ?? "", /GATEWAY_REQUIRE_VERTEX_WITNESS=1/);
  const candidate = job.steps.find((step: { id?: string }) => step.id === "candidate");
  assert.equal(candidate?.uses, "./.github/actions/restore-gateway-package");
  assert.deepEqual(candidate?.with, {
    "producer-result": "${{ needs.plugin-package.result }}",
    "artifact-id": "${{ needs.plugin-package.outputs.artifact-id }}",
    identity: "${{ needs.plugin-package.outputs.identity }}",
    sha256: "${{ needs.plugin-package.outputs.sha256 }}",
    directory: "${{ runner.temp }}/verified-gateway-candidate",
  });
  const matrix = job.steps.find((step: { name?: string }) => step.name === "Full gateway conformance matrix");
  assert.ok(matrix, "gateway job runs the full matrix");
  assert.equal(matrix.env?.AI_GATEWAY_PLUGIN_DIR, candidate.with.directory);
  assert.equal(matrix.env?.AI_GATEWAY_CANDIDATE_TAR, "${{ steps.candidate.outputs.archive }}");
  assert.equal(matrix.env?.AI_GATEWAY_CANDIDATE_TAR_SHA256, candidate.with.sha256);
  assert.match(matrix.run, /test -n "\$AI_GATEWAY_CANDIDATE_TAR" && test -d "\$AI_GATEWAY_PLUGIN_DIR"[\s\S]*exit 1[\s\S]*mise run test-conformance-gateway/);
  assert.ok(job.steps.indexOf(candidate) < job.steps.indexOf(matrix));
  const pinned = /grafana_version: \$\{GRAFANA_VERSION:-(nightly@sha256:[0-9a-f]{64})\}/.exec(readFileSync(resolve(repository, "ai-gateway/docker-compose.yaml"), "utf8"))?.[1];
  assert.ok(pinned, "ai-gateway/docker-compose.yaml pins the end-to-end Grafana nightly by digest");
  assert.equal(matrix.env?.GRAFANA_VERSION, pinned, "gateway conformance and plugin e2e use the same Grafana");
  assert.ok(job.steps.some((step: { uses?: string; if?: string }) => step.uses?.startsWith("actions/upload-artifact@") && step.if?.endsWith("&& (always()) }}")));
  for (const step of job.steps) assert.equal(step["continue-on-error"], undefined);
  const required = workflow.jobs["conformance-test"];
  assert.equal(required.name, "conformance-test");
  assert.equal(required.if, "${{ always() }}");
  assert.deepEqual(required.needs, ["direct-conformance-test", "gateway-conformance-test"]);
  assert.equal(required["continue-on-error"], undefined);
  const gate = required.steps.find((step: { name?: string }) => step.name === "Require both conformance suites");
  assert.match(gate?.run ?? "", /test "\$DIRECT_RESULT" = success && test "\$GATEWAY_RESULT" = success/);
  assert.equal(gate?.env?.DIRECT_RESULT, "${{ needs.direct-conformance-test.result }}");
  assert.equal(gate?.env?.GATEWAY_RESULT, "${{ needs.gateway-conformance-test.result }}");
  assert.deepEqual(workflow.jobs["plugin-validation"].needs, ["plugin-build", "gateway-test", "plugin-package"]);
  for (const [name, other] of Object.entries(workflow.jobs) as [string, { needs?: string | string[] }][]) {
    if (name === "conformance-test") continue;
    const needs = typeof other.needs === "string" ? [other.needs] : other.needs ?? [];
    assert.ok(!needs.includes("gateway-conformance-test"), `${name} must not depend directly on gateway conformance`);
  }
});
