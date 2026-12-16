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
export const eventName = z.enum(["push", "pull_request", "merge_group"]);
export const workflowStatus = z.enum(["completed", "in_progress", "queued", "requested", "pending", "waiting"]);
const runShape = z.object({ id: positive, run_attempt: positive, workflow_id: z.literal(322535548), path: z.literal(".github/workflows/ci.yml"),
  head_sha: revision, repository: z.object({ id: z.literal(repositoryId), full_name: z.literal(repository), private: z.literal(false) }),
  head_repository: z.object({ id: positive, full_name: z.string(), private: z.boolean() }).nullish().catch(undefined),
  head_branch: z.string().nullish().catch(undefined), pull_requests: z.unknown().optional(),
  event: eventName, status: workflowStatus, conclusion: workflowConclusion.nullable(), run_started_at: date });
export const stepConclusion = z.enum(["success", "failure", "cancelled", "skipped", "absent"]);
const stepShape = z.object({ name: z.string(), conclusion: stepConclusion.exclude(["absent"]).nullable(),
  started_at: date.nullable(), completed_at: date.nullable() });
const jobShape = z.object({ name: z.string(), id: positive, run_id: positive, run_attempt: positive, head_sha: revision,
  conclusion: z.string().nullable(), steps: z.array(stepShape) });
export const artifactShape = z.object({ name: z.string(), id: positive, digest: z.string().regex(/^sha256:[a-f0-9]{64}$/).nullish(),
  created_at: date, size_in_bytes: positive, expired: z.boolean(), workflow_run: z.object({ id: positive,
    repository_id: z.literal(repositoryId), head_repository_id: positive.nullish().catch(undefined), head_sha: revision }) });

export function hash(bytes: Buffer) {
  return createHash("sha256").update(bytes).digest("hex");
}

export function command(binary: string, args: string[], maxBuffer = sizeLimit) {
  const env = binary === "gh" ? { ...process.env, GH_DEBUG: "" } : { PATH: process.env.PATH, SYSTEMROOT: process.env.SYSTEMROOT };
  const result = spawnSync(binary, args, { maxBuffer, timeout: 45_000, env });
  if (result.status !== 0) throw new Error("could not read public CI evidence");
  return result.stdout;
}

type API = (endpoint: string, pages?: boolean) => Buffer;
const github: API = (endpoint, pages) => command("gh", ["api", "--hostname", "github.com",
  ...(pages ? ["--paginate", "--slurp"] : []), ...(endpoint.endsWith("/logs") ? ["--allow-escape-sequences"] : []), endpoint]);

export function publicAttempt(runId: number, attempt: number, api = github) {
  positive.parse(runId);
  positive.parse(attempt);
  const runPath = `${path}/actions/runs/${runId}`;
  const attemptPath = `${runPath}/attempts/${attempt}`;
  const run = runShape.parse(JSON.parse(api(attemptPath).toString("utf8")));
  if (run.id !== runId || run.run_attempt !== attempt || (run.status === "completed") !== (run.conclusion !== null)) {
    throw new Error("CI attempt mismatch");
  }
  const pages = z.array(z.object({ jobs: z.array(jobShape) })).parse(JSON.parse(api(`${attemptPath}/jobs?per_page=100`, true).toString("utf8")));
  const readCommit = (sha: string) => {
    const commit = z.object({ sha: revision, tree: z.object({ sha: revision }), parents: z.array(z.object({ sha: revision })),
      committer: z.object({ name: z.string(), email: z.string() }).nullish().catch(undefined),
      verification: z.object({ verified: z.boolean(), reason: z.string() }).nullish().catch(undefined) })
      .parse(JSON.parse(api(`${path}/git/commits/${revision.parse(sha)}`).toString("utf8")));
    if (commit.sha !== sha) throw new Error("checkout commit mismatch");
    return commit;
  };
  const isVerified = (commit: ReturnType<typeof readCommit>) => commit.verification?.verified === true && commit.verification.reason === "valid";
  const isGitHubMerge = (commit: ReturnType<typeof readCommit>) => {
    if (!isVerified(commit) || commit.parents.length !== 2 || commit.committer?.name !== "GitHub" || commit.committer.email !== "noreply@github.com") return false;
    const attribution = z.object({ sha: revision, committer: z.object({ login: z.literal("web-flow") }),
      commit: z.object({ tree: z.object({ sha: revision }), verification: z.object({ verified: z.literal(true), reason: z.literal("valid") }) }),
      parents: z.tuple([z.object({ sha: revision }), z.object({ sha: revision })]) })
      .parse(JSON.parse(api(`${path}/commits/${commit.sha}`).toString("utf8")));
    return attribution.sha === commit.sha && attribution.commit.tree.sha === commit.tree.sha &&
      attribution.parents.every((parent, index) => parent.sha === commit.parents[index].sha);
  };
  return { run, job: (name: string) => {
    const matching = pages.flatMap(page => page.jobs).filter(job => job.name === name);
    const [job] = matching;
    if (matching.length > 1 || job && (job.run_id !== runId || job.run_attempt !== attempt || job.head_sha !== run.head_sha)) {
      throw new Error("CI job mismatch");
    }
    return job;
  }, artifacts: () => z.array(z.object({ artifacts: z.array(z.unknown()) }))
    .parse(JSON.parse(api(`${runPath}/artifacts?per_page=100`, true).toString("utf8"))).flatMap(page => page.artifacts),
  jobLog: (jobId: number) => api(`${path}/actions/jobs/${positive.parse(jobId)}/logs`),
  artifact: (artifactId: number) => artifactShape.parse(JSON.parse(api(`${path}/actions/artifacts/${positive.parse(artifactId)}`).toString("utf8"))),
  checkoutTree: (checkoutRevision: string) => {
    const checkoutTree = readCommit(run.head_sha).tree.sha;
    if (checkoutRevision !== run.head_sha) {
      if (run.event !== "pull_request") throw new Error("checkout revision differs from CI candidate");
      const merge = readCommit(checkoutRevision);
      if (merge.tree.sha !== checkoutTree || merge.parents.length !== 2 || merge.parents[1].sha !== run.head_sha) {
        throw new Error("checkout is not a same-tree merge of the CI candidate");
      }
    }
    return checkoutTree;
  }, responsesCheckout: (checkoutRevision: string, pullRequestNumber?: number) => {
    const source = readCommit(run.head_sha);
    if (checkoutRevision === source.sha && run.event !== "pull_request") return { tree: source.tree.sha, inputRevision: source.sha };
    if (run.event !== "pull_request") throw new Error("checkout revision differs from CI candidate");
    const merge = readCommit(checkoutRevision);
    if (merge.parents.length !== 2 || merge.parents[1].sha !== source.sha) throw new Error("checkout is not a merge of the CI candidate");
    if (merge.tree.sha === source.tree.sha) return { tree: source.tree.sha, inputRevision: source.sha };

    const canonicalRef = z.object({ sha: revision, ref: z.string().min(1), repo: z.object({ id: z.literal(repositoryId) }) });
    const [pr] = z.tuple([z.object({ number: positive, head: canonicalRef, base: canonicalRef })]).parse(run.pull_requests);
    if (pr.number !== pullRequestNumber || pr.head.sha !== source.sha || pr.head.ref !== run.head_branch || !isVerified(source) || !isGitHubMerge(merge)) {
      throw new Error("different-tree checkout lacks verified pull request attribution");
    }
    const baseRevision = merge.parents[0].sha;
    if (baseRevision !== pr.base.sha) {
      const baseMerge = readCommit(baseRevision);
      if (!isGitHubMerge(baseMerge) || baseMerge.parents[1].sha !== pr.base.sha) throw new Error("checkout does not merge the canonical base");
    }
    return { tree: merge.tree.sha, inputRevision: merge.sha,
      testedMerge: { pullRequest: pr.number, baseRevision, baseSourceRevision: pr.base.sha } };
  }, download: (artifact: z.infer<typeof artifactShape>) => {
    if (artifact.expired || !artifact.digest || artifact.size_in_bytes > sizeLimit) throw new Error("CI archive unavailable");
    const bytes = api(`${path}/actions/artifacts/${artifact.id}/zip`);
    if (bytes.length !== artifact.size_in_bytes || hash(bytes) !== artifact.digest.slice(7)) throw new Error("CI archive digest mismatch");
    return bytes;
  } };
}

export function namedStep(job: z.infer<typeof jobShape> | undefined, name: string) {
  const steps = job?.steps.filter(value => value.name === name) ?? [];
  if (steps.length > 1) throw new Error("ambiguous CI step");
  return steps[0];
}

export function attemptEvidence(runId: number, attempt: number, api = github) {
  return inboundAttemptEvidence(publicAttempt(runId, attempt, api));
}

export function inboundAttemptEvidence(ci: ReturnType<typeof publicAttempt>) {
  const { run } = ci;
  if (!run.conclusion) throw new Error("CI attempt is not completed");
  const { id: runId, run_attempt: attempt } = run;
  const job = ci.job("Gateway conformance");
  const replay = namedStep(job, "Verify and replay the full recorded inbound inventory");
  const upload = namedStep(job, "Upload recorded inbound reports");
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
    artifacts = ci.artifacts().flatMap(raw => {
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
    projection: (checkoutRevision: string, bytes: Buffer) => ({ sourceRevision: run.head_sha, checkoutRevision,
      checkoutTree: ci.checkoutTree(checkoutRevision), reportSha256: hash(bytes), runId, jobId: job.id, attempt,
      artifactId: artifact.id, verifiedAt, stepConclusion: runOutcome }),
    read: <T,>(read: (file: (name: string) => Buffer | undefined) => T) => readInboundArchive(ci.download(artifact), read),
  };
}

export function withZip<T>(bytes: Buffer, read: (entries: string[], file: (name: string) => Buffer) => T) {
  const directory = mkdtempSync(join(tmpdir(), "gateway-compatibility-"));
  try {
    const zip = join(directory, "evidence.zip");
    writeFileSync(zip, bytes, { mode: 0o600 });
    const entries = command("unzip", ["-Z1", zip], 128 * 1024).toString("utf8").trimEnd().split("\n");
    return read(entries, name => command("unzip", ["-p", zip, name], 2 * 1024 * 1024));
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

function readInboundArchive<T>(bytes: Buffer, read: (file: (name: string) => Buffer | undefined) => T) {
  return withZip(bytes, (entries, file) => {
    const reports = entries.filter(name => /^conformance-[A-Za-z0-9]+\/report\.json$/.test(name));
    if (reports.length !== 1 || entries.length !== new Set(entries).size) throw new Error("expected one unambiguous inbound report");
    const prefix = reports[0].split("/")[0];
    const names = new Set(entries);
    return read(name => {
      if (!/^(report|inbound-[0-9]+)\.json$/.test(name) || !names.has(`${prefix}/${name}`)) return;
      return file(`${prefix}/${name}`);
    });
  });
}
