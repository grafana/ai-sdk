import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { z } from "zod";

export const revision = z.string().regex(/^[a-f0-9]{40}$/);
export const sha256 = z.string().regex(/^[a-f0-9]{64}$/);
export const positive = z.number().int().positive();
const date = z.iso.datetime();
export const workflowConclusion = z.enum(["success", "failure", "cancelled", "skipped", "neutral", "action_required", "timed_out", "startup_failure", "stale"]);
const repository = "grafana/ai-sdk";
const repositoryId = 1315458055;
const path = `repos/${repository}`;
const artifactName = "gateway-inbound-platform-host";
const sizeLimit = 16 * 1024 * 1024;
const runShape = z.object({ id: positive, run_attempt: positive, workflow_id: z.literal(322535548), path: z.literal(".github/workflows/ci.yml"),
  head_sha: revision, repository: z.object({ id: z.literal(repositoryId), full_name: z.literal(repository), private: z.literal(false) }),
  event: z.enum(["push", "pull_request", "merge_group"]), status: z.literal("completed"), conclusion: workflowConclusion, run_started_at: date });
const stepShape = z.object({ name: z.string(), conclusion: z.enum(["success", "failure", "cancelled", "skipped"]),
  started_at: date.nullable(), completed_at: date.nullable() });
const jobShape = z.object({ name: z.string(), id: positive, run_id: positive, run_attempt: positive, head_sha: revision,
  conclusion: z.string(), steps: z.array(stepShape) });
const artifactShape = z.object({ name: z.string(), id: positive, digest: z.string().regex(/^sha256:[a-f0-9]{64}$/).nullish(),
  created_at: date, size_in_bytes: positive, expired: z.boolean(), workflow_run: z.object({ id: positive,
    repository_id: z.literal(repositoryId), head_sha: revision }) });

export function hash(bytes: Buffer) {
  return createHash("sha256").update(bytes).digest("hex");
}

function command(binary: string, args: string[], maxBuffer = sizeLimit) {
  const env = binary === "gh" ? { ...process.env, GH_DEBUG: "" } : { PATH: process.env.PATH, SYSTEMROOT: process.env.SYSTEMROOT };
  const result = spawnSync(binary, args, { maxBuffer, timeout: 45_000, env });
  if (result.status !== 0) throw new Error("could not read public CI evidence");
  return result.stdout;
}

type API = (endpoint: string, pages?: boolean) => Buffer;
const github: API = (endpoint, pages) => command("gh", ["api", "--hostname", "github.com", ...(pages ? ["--paginate", "--slurp"] : []), endpoint]);

export function attemptEvidence(runId: number, attempt: number, api = github) {
  positive.parse(runId);
  positive.parse(attempt);
  const runPath = `${path}/actions/runs/${runId}`;
  const attemptPath = `${runPath}/attempts/${attempt}`;
  const run = runShape.parse(JSON.parse(api(attemptPath).toString("utf8")));
  if (run.id !== runId || run.run_attempt !== attempt) throw new Error("CI attempt mismatch");
  const jobs = z.array(z.object({ jobs: z.array(jobShape) })).parse(JSON.parse(api(`${attemptPath}/jobs?per_page=100`, true).toString("utf8")));
  const matching = jobs.flatMap(page => page.jobs).filter(job => job.name === "Gateway conformance");
  if (matching.length > 1) throw new Error("ambiguous Gateway conformance job");
  const job = matching[0];
  if (job && (job.run_id !== runId || job.run_attempt !== attempt || job.head_sha !== run.head_sha)) throw new Error("CI job mismatch");
  const step = (name: string) => {
    const steps = job?.steps.filter(value => value.name === name) ?? [];
    if (steps.length > 1) throw new Error("ambiguous Gateway conformance step");
    return steps[0];
  };
  const replay = step("Verify and replay the full recorded inbound inventory");
  const upload = step("Upload recorded inbound reports");
  const runOutcome = replay?.conclusion ?? "absent";
  const missingStatus = runOutcome === "failure" ? "failed" : runOutcome === "success" ? "evidence-unavailable" :
    runOutcome === "cancelled" || ["failure", "cancelled"].includes(job?.conclusion ?? run.conclusion) ? "blocked" : "not-run";
  const verifiedAt = runOutcome !== "skipped" && replay?.started_at ? replay.completed_at : null;
  const context = { runId, attempt, jobId: job?.id ?? null, event: run.event, sourceRevision: run.head_sha,
    startedAt: run.run_started_at, workflowConclusion: run.conclusion, verifiedAt, stepConclusion: runOutcome, missingStatus } as const;
  const absent = (missingReason: string) => ({ ...context, artifact: null, missingReason });
  if (!job || !verifiedAt || (runOutcome !== "success" && runOutcome !== "failure") ||
      upload?.conclusion !== "success" || !upload.started_at || !upload.completed_at ||
      Date.parse(upload.started_at) < Date.parse(verifiedAt)) return absent("no-verified-archive-for-attempt");
  const uploadStart = Date.parse(upload.started_at);
  const uploadEnd = Date.parse(upload.completed_at);

  let artifacts: z.infer<typeof artifactShape>[];
  try {
    const pages = z.array(z.object({ artifacts: z.array(z.unknown()) })).parse(JSON.parse(api(`${runPath}/artifacts?per_page=100`, true).toString("utf8")));
    artifacts = pages.flatMap(page => page.artifacts).flatMap(raw => {
      if ((raw as { name?: unknown } | null)?.name !== artifactName) return [];
      const artifact = artifactShape.parse(raw);
      const created = Date.parse(artifact.created_at);
      return created >= uploadStart && created <= uploadEnd ? [artifact] : [];
    });
  } catch { return absent("archive-metadata-unavailable"); }
  if (!artifacts.length) return absent("no-verified-archive-for-attempt");
  const [artifact] = artifacts;
  if (artifacts.length !== 1 || artifact.workflow_run.id !== runId || artifact.workflow_run.head_sha !== run.head_sha) {
    return absent("archive-attempt-mismatch");
  }
  if (artifact.expired || !artifact.digest) return absent("archive-expired-or-digest-unavailable");
  const digest = artifact.digest.slice(7);
  return { ...context, artifact: { id: artifact.id, sha256: digest },
    projection: (checkoutRevision: string, bytes: Buffer) => {
      const readCommit = (sha: string) => {
        const commit = z.object({ sha: revision, tree: z.object({ sha: revision }), parents: z.array(z.object({ sha: revision })) })
          .parse(JSON.parse(api(`${path}/git/commits/${revision.parse(sha)}`).toString("utf8")));
        if (commit.sha !== sha) throw new Error("checkout commit mismatch");
        return commit;
      };
      const checkoutTree = readCommit(run.head_sha).tree.sha;
      if (checkoutRevision !== run.head_sha) {
        if (run.event !== "pull_request") throw new Error("checkout revision differs from CI candidate");
        const merge = readCommit(checkoutRevision);
        if (merge.tree.sha !== checkoutTree || merge.parents.length !== 2 || merge.parents[1].sha !== run.head_sha) {
          throw new Error("checkout is not a same-tree merge of the CI candidate");
        }
      }
      return { sourceRevision: run.head_sha, checkoutRevision, checkoutTree, reportSha256: hash(bytes),
        runId, jobId: job.id, attempt, artifactId: artifact.id, verifiedAt, stepConclusion: runOutcome };
    },
    read: <T,>(read: (file: (name: string) => Buffer | undefined) => T) => {
      if (artifact.size_in_bytes > sizeLimit) throw new Error("CI archive exceeded the size limit");
      const bytes = api(`${path}/actions/artifacts/${artifact.id}/zip`);
      if (bytes.length !== artifact.size_in_bytes || hash(bytes) !== digest) throw new Error("CI archive digest mismatch");
      return readArchive(bytes, read);
    },
  };
}

function readArchive<T>(bytes: Buffer, read: (file: (name: string) => Buffer | undefined) => T) {
  const directory = mkdtempSync(join(tmpdir(), "gateway-compatibility-"));
  try {
    const zip = join(directory, "evidence.zip");
    writeFileSync(zip, bytes, { mode: 0o600 });
    const entries = command("unzip", ["-Z1", zip], 128 * 1024).toString("utf8").trimEnd().split("\n");
    const reports = entries.filter(name => /^conformance-[A-Za-z0-9]+\/report\.json$/.test(name));
    if (reports.length !== 1 || entries.length !== new Set(entries).size) throw new Error("expected one unambiguous inbound report");
    const prefix = reports[0].split("/")[0];
    const names = new Set(entries);
    return read(name => {
      if (!/^(report|inbound-[0-9]+)\.json$/.test(name) || !names.has(`${prefix}/${name}`)) return;
      return command("unzip", ["-p", zip, `${prefix}/${name}`], 2 * 1024 * 1024);
    });
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}
