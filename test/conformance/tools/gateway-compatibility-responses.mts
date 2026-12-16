import { isDeepStrictEqual } from "node:util";
import { z } from "zod";
import { parseRequestSnapshots } from "./common.mts";
import { isStreamingInput } from "./fixture-inventory.mts";
import { artifactShape, command, eventName, hash, namedStep, positive, publicAttempt, revision, sha256, stepConclusion, withZip } from "./gateway-compatibility-ci.mts";
import { pinnedModule } from "./gateway-conformance.mts";

const audited = [{ runId: 49830017363, attempt: 1, jobId: 153535337734,
  sourceRevision: "753e22911a3706674fc7d111368a19b4d17dcaa7", checkoutRevision: "bb1a277155915081840a84f8aaf6bb08bd0d5c2c",
  artifactId: 17016555049, sha256: "50a4833e1f36195f1d2a0d7c586e54a934991042c925ff22c5d1a584c5e53b02" }] as const;
const backend = "openai-responses";
const jobName = "direct-conformance-test";
const replayName = "Verify and replay the required recorded Responses inventory";
const uploadName = "Upload required recorded Responses evidence";
const fixtureRoot = "test/conformance/openai/recorded";
const tools = "test/conformance/tools";
const client = z.enum(["openai-go", "openai-node"]);
const clientVersion = z.string().regex(/^v?\d+\.\d+\.\d+$/);
const rowId = z.string().regex(/^inbound\/[a-z0-9-]+\/openai-responses\/(openai-go|openai-node)$/);
const tape = z.string().regex(/^input(?:-[1-9]\d*)?\.chunks\.txt$/);
const model = z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9.-]{0,99}$/);
const count = z.number().int().nonnegative();
const observations = z.array(z.strictObject({ events: positive, interim: count, terminalStatus: z.literal("completed"), toolContinuation: z.boolean() }));
const leg = z.strictObject({ transport: z.literal("https"), sdkInvocations: positive, nativeRequests: positive,
  credentialMatched: z.literal(true), observations });
const refusals = z.tuple([
  z.strictObject({ method: z.literal("POST"), authenticated: z.literal(false), status: z.literal(401) }),
  z.strictObject({ method: z.literal("GET"), authenticated: z.literal(true), status: z.literal(405), allow: z.literal("POST") }),
  z.strictObject({ method: z.literal("POST"), authenticated: z.literal(true), status: z.literal(400), parameter: z.literal("store") }),
]);
const summaryRow = z.strictObject({ id: rowId, client, clientVersion, outcome: z.literal("passed"), invoked: z.literal(true),
  fixtureSource: z.literal("vercel-adapter-native-jsonl"), inputs: z.array(z.strictObject({ name: tape, sha256 })),
  publicTransport: z.literal("https"), direct: leg, mounted: leg, refusals, refusalNativeRequestCount: z.literal(0) });
const summary = z.strictObject({ version: z.literal(1), candidate: z.strictObject({ revision,
    runID: z.string().regex(/^[1-9]\d*$/), attempt: z.string().regex(/^[1-9]\d*$/), event: eventName }),
  filter: z.strictObject({ lane: z.literal("inbound"), nativeBackend: z.literal(backend) }), profiles: z.tuple([z.literal(backend)]),
  expectedRows: z.array(rowId), status: z.literal("passed"), build: z.strictObject({ revision,
    host: z.literal("platform-test-host"), pluginRace: z.literal(true), hostRace: z.literal(true),
    pluginTestTrust: z.literal("gatewaytest"), pluginHostBuildMs: count, goDriverBuildMs: count }), rows: z.array(summaryRow) });
const reportedRow = summaryRow.extend({ scenario: z.string().regex(/^[a-z0-9-]+$/), nativeRequestModel: model });
const target = { fixtureOrigin: "recorded", host: "platform-test-host", api: backend, mode: "stream", routeScope: "namespace",
  tlsTrust: "run-owned-test-ca", directCredentialRole: "direct-replay-bearer", inboundCredentialRole: "test-host-bearer",
  mountedNativeCredentialRole: "provider-replay-bearer" } as const;
const evidenceKind = "ci-verified-recorded-summary";
const responsesStep = z.enum([...stepConclusion.options, "pending"]);
export const responsesReportSchema = z.strictObject({ evidenceKind: z.literal(evidenceKind).nullable(), target: z.strictObject({
  fixtureOrigin: z.literal(target.fixtureOrigin), host: z.literal(target.host), api: z.literal(target.api), mode: z.literal(target.mode),
  routeScope: z.literal(target.routeScope), tlsTrust: z.literal(target.tlsTrust), directCredentialRole: z.literal(target.directCredentialRole),
  inboundCredentialRole: z.literal(target.inboundCredentialRole), mountedNativeCredentialRole: z.literal(target.mountedNativeCredentialRole) }),
  jobId: positive.nullable(), stepConclusion: responsesStep, uploadConclusion: responsesStep, replayCompletedAt: z.iso.datetime().nullable(),
  status: z.enum(["passed", "failed", "blocked", "not-run", "pending", "evidence-unavailable"]), limitation: z.enum([
    "replay-step-not-run", "replay-step-did-not-pass", "upload-step-did-not-pass", "direct-evidence-pending",
    "attempt-not-audited", "archive-or-candidate-verification-failed",
  ]).nullable(), checkoutRevision: revision.nullable(), checkoutTree: revision.nullable(),
  artifact: z.strictObject({ id: positive, sha256 }).nullable(), expectedRows: positive.nullable(), rows: z.array(reportedRow),
});
type ResponsesReport = z.infer<typeof responsesReportSchema>;

function check(condition: unknown): asserts condition {
  if (!condition) throw new Error("Responses evidence does not match the admitted contract");
}

export function verifyResponsesSummary(repository: string, sourceRevision: string, checkoutTree: string,
  candidate: z.infer<typeof summary>["candidate"], raw: unknown) {
  const value = summary.parse(raw);
  check(isDeepStrictEqual(value.candidate, candidate) && value.build.revision === candidate.revision);
  const git = (...args: string[]) => command("git", ["--no-replace-objects", "-C", repository, ...args]);
  check(git("rev-parse", "--verify", `${sourceRevision}^{tree}`).toString("utf8").trim() === checkoutTree);
  const blob = (path: string) => git("show", `${sourceRevision}:${path}`);
  const expected = z.array(z.strictObject({ id: rowId, turns: positive })).nonempty().parse(
    JSON.parse(blob(`${tools}/gateway-responses-ci-inventory.json`).toString("utf8")));
  const ids = new Set(expected.map(row => row.id));
  const results = new Map(value.rows.map(row => [row.id, row]));
  check(ids.size === expected.length && value.expectedRows.length === ids.size &&
    new Set(value.expectedRows).size === ids.size && value.expectedRows.every(id => ids.has(id)) &&
    value.rows.length === ids.size && results.size === ids.size);
  const pins = { "openai-go": pinnedModule(blob("ai-gateway/go.mod").toString("utf8"), "github.com/openai/openai-go/v4"),
    "openai-node": z.object({ dependencies: z.object({ openai: clientVersion }) }).parse(JSON.parse(blob(`${tools}/package.json`).toString("utf8"))).dependencies.openai };
  return expected.map(({ id, turns }) => {
    const [, scenario, , sdk] = id.split("/");
    const sdkClient = client.parse(sdk);
    const row = results.get(id);
    check(row && row.client === sdkClient && row.clientVersion === pins[sdkClient]);
    const dir = `${fixtureRoot}/${scenario}`;
    const names = git("ls-tree", "--name-only", "-z", `${sourceRevision}:${dir}`).toString("utf8").split("\0")
      .filter(name => name === "input.response.json" || isStreamingInput(name));
    const inputs = turns === 1 ? ["input.chunks.txt"] : Array.from({ length: turns }, (_, i) => `input-${i + 1}.chunks.txt`);
    check(isDeepStrictEqual(new Set(names), new Set(inputs)) && row.inputs.length === turns);
    for (const [i, name] of inputs.entries()) {
      const bytes = blob(`${dir}/${name}`);
      z.object({ type: z.literal("response.completed"), response: z.object({ status: z.literal("completed") }) })
        .parse(JSON.parse(bytes.toString("utf8").trimEnd().split("\n").at(-1)!));
      check(isDeepStrictEqual(row.inputs[i], { name, sha256: hash(bytes) }));
    }
    const requests = parseRequestSnapshots(blob(`${dir}/expected-requests.jsonl`).toString("utf8"));
    check(requests.length === turns && requests.every(req => req.method === "POST" && req.path === "/v1/responses"));
    const models = requests.map(req => z.object({ model }).parse(req.body).model);
    check(models.every(value => value === models[0]));
    check(isDeepStrictEqual(row.direct, row.mounted) && row.direct.sdkInvocations === turns &&
      row.direct.nativeRequests === turns && row.direct.observations.length === turns &&
      row.direct.observations.every((obs, i) => obs.interim < obs.events && obs.toolContinuation === (i > 0)));
    return { ...row, scenario, nativeRequestModel: models[0] };
  });
}

export function responsesReport(repository: string, ci: ReturnType<typeof publicAttempt>): ResponsesReport {
  const { run } = ci;
  const job = ci.job(jobName);
  const replay = namedStep(job, replayName);
  const upload = namedStep(job, uploadName);
  const at = replay?.started_at && replay.conclusion && replay.conclusion !== "skipped" ? replay.completed_at : null;
  const outcome = (step: ReturnType<typeof namedStep>) => step ? step.conclusion ?? "pending" : "absent";
  const base = { target, jobId: job?.id ?? null, stepConclusion: outcome(replay), uploadConclusion: outcome(upload), replayCompletedAt: at } as const;
  const missing = (status: ResponsesReport["status"], limitation: ResponsesReport["limitation"]): ResponsesReport =>
    responsesReportSchema.parse({ ...base, status, limitation, evidenceKind: null, checkoutRevision: null, checkoutTree: null,
      artifact: null, expectedRows: null, rows: [] });
  if (base.stepConclusion === "failure") return missing("failed", "replay-step-did-not-pass");
  if (base.stepConclusion === "success" && ["failure", "cancelled", "skipped"].includes(base.uploadConclusion)) {
    return missing("evidence-unavailable", "upload-step-did-not-pass");
  }
  if (base.stepConclusion === "cancelled" || (base.stepConclusion !== "success" &&
      ["failure", "cancelled"].includes(job?.conclusion ?? run.conclusion ?? ""))) return missing("blocked", "replay-step-not-run");
  const jobPending = job?.conclusion === null;
  if (base.stepConclusion === "pending" || (jobPending && ["absent", "success"].includes(base.stepConclusion))) {
    return jobPending && run.status !== "completed" ? missing("pending", "direct-evidence-pending") : missing("evidence-unavailable", "archive-or-candidate-verification-failed");
  }
  if (replay?.conclusion !== "success") return missing("not-run", "replay-step-not-run");
  const pin = audited.find(entry => entry.runId === run.id && entry.attempt === run.run_attempt &&
    entry.jobId === job?.id && entry.sourceRevision === run.head_sha);
  if (!pin) return missing("evidence-unavailable", "attempt-not-audited");
  try {
    check(job?.conclusion === "success" && replay.started_at && at && Date.parse(replay.started_at) <= Date.parse(at) &&
      upload?.conclusion === "success" && upload.started_at && upload.completed_at && Date.parse(at) <= Date.parse(upload.started_at));
    const name = `gateway-recorded-responses-${pin.checkoutRevision}-${pin.attempt}`;
    const [artifact] = z.tuple([artifactShape]).parse(ci.artifacts().filter(item => (item as { name?: unknown } | null)?.name === name));
    check(artifact.id === pin.artifactId && artifact.digest === `sha256:${pin.sha256}` && artifact.workflow_run.id === run.id &&
      artifact.workflow_run.head_sha === run.head_sha && Date.parse(artifact.created_at) >= Date.parse(upload.started_at) &&
      Date.parse(artifact.created_at) <= Date.parse(upload.completed_at));
    const checkoutTree = ci.checkoutTree(pin.checkoutRevision);
    const rows = withZip(ci.download(artifact), (entries, file) => {
      check(isDeepStrictEqual(entries, ["evidence.json"]));
      return verifyResponsesSummary(repository, run.head_sha, checkoutTree, { revision: pin.checkoutRevision,
        runID: String(run.id), attempt: String(run.run_attempt), event: run.event }, JSON.parse(file("evidence.json").toString("utf8")));
    });
    return responsesReportSchema.parse({ ...base, status: "passed", limitation: null, evidenceKind, checkoutRevision: pin.checkoutRevision, checkoutTree,
      artifact: { id: pin.artifactId, sha256: pin.sha256 }, expectedRows: rows.length, rows });
  } catch {
    return missing("evidence-unavailable", "archive-or-candidate-verification-failed");
  }
}
