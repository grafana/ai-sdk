import { isDeepStrictEqual } from "node:util";
import { z } from "zod";
import { parseRequestSnapshots } from "./common.mts";
import { isStreamingInput } from "./fixture-inventory.mts";
import { command, eventName, hash, namedStep, positive, publicAttempt, revision, sha256, stepConclusion, withZip } from "./gateway-compatibility-ci.mts";
import { terminalReport, terminalSummary, verifyResponsesTerminals } from "./gateway-compatibility-responses-terminals.mts";
import { pinnedModule } from "./gateway-conformance.mts";

type ProducerFlavor = "initial" | "recorded-breadth" | "terminals";
const reviewedProducers: Readonly<Partial<Record<string, ProducerFlavor>>> = {
  "2507636131edb182e8062d94d34a125555e563584fc09b471e08f69f21dbc0f1": "initial",
  fece78f2eeff5237b7199975ec8b82901c56b596a370d1b09052d424a5ea00cb: "recorded-breadth",
  "0168aa8819feb20e5c7cffa58b27e2e92e5867b5a3eae565cee6fd75d3fd96f0": "terminals",
};
const checkoutAction = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1";
const uploadAction = "actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9";
const backend = "openai-responses";
const jobName = "direct-conformance-test";
const replayName = "Verify and replay the required recorded Responses inventory";
const uploadName = "Upload required recorded Responses evidence";
const fixtureRoot = "test/conformance/openai/recorded";
const tools = "test/conformance/tools";
const client = z.enum(["openai-go", "openai-node"]);
const clientVersion = z.string().regex(/^v?\d+\.\d+\.\d+$/);
const rowId = z.string().regex(/^inbound\/[a-z0-9-]+\/openai-responses\/(openai-go|openai-node)$/);
const inventory = z.array(z.strictObject({ id: rowId, turns: positive })).nonempty();
const tape = z.string().regex(/^input(?:-[1-9]\d*)?\.chunks\.txt$/);
const model = z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9.-]{0,99}$/);
const count = z.number().int().nonnegative();
const observation = z.strictObject({ events: positive, interim: count, terminalStatus: z.literal("completed"), toolContinuation: z.boolean() });
const leg = z.strictObject({ transport: z.literal("https"), sdkInvocations: positive, nativeRequests: positive,
  credentialMatched: z.literal(true), observations: z.array(observation) });
const expandedLeg = leg.extend({ observations: z.array(observation.extend({ functionCalls: count, sdkRequestMatched: z.literal(true) })) });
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
const expandedRow = summaryRow.extend({ direct: expandedLeg, mounted: expandedLeg });
const expandedSummary = summary.extend({ rows: z.array(expandedRow) });
const summaryWithTerminals = expandedSummary.extend({ terminals: terminalSummary });
const fixtureIdentity = { scenario: z.string().regex(/^[a-z0-9-]+$/), nativeRequestModel: model };
const reportedRow = z.union([summaryRow.extend(fixtureIdentity), expandedRow.extend(fixtureIdentity)]);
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
    "replay-step-not-run", "replay-step-did-not-pass", "upload-step-did-not-pass", "direct-evidence-pending", "workflow-cancelled",
    "untrusted-head-repository", "ineligible-push-ref", "unreviewed-producer", "checkout-attribution-unverified",
    "tested-checkout-unavailable", "archive-or-candidate-verification-failed",
  ]).nullable(), checkoutRevision: revision.nullable(), checkoutTree: revision.nullable(),
  testedMerge: z.strictObject({ pullRequest: positive, baseRevision: revision, baseSourceRevision: revision }).optional(),
  artifact: z.strictObject({ id: positive, sha256 }).nullable(), expectedRows: positive.nullable(), rows: z.array(reportedRow),
  terminals: terminalReport.optional(),
});
type ResponsesReport = z.infer<typeof responsesReportSchema>;

function check(condition: unknown): asserts condition {
  if (!condition) throw new Error("Responses evidence does not match the admitted contract");
}

function candidateGit(repository: string, sourceRevision: string) {
  const git = (...args: string[]) => command("git", ["--no-replace-objects", "-C", repository, ...args]);
  const blob = (path: string) => git("show", `${sourceRevision}:${path}`);
  const json = (path: string): unknown => JSON.parse(blob(path).toString("utf8"));
  return { git, blob, json, expected: () => inventory.parse(json(`${tools}/gateway-responses-ci-inventory.json`)) };
}

export function responsesProducerFingerprint(repository: string, sourceRevision: string) {
  const { git, json } = candidateGit(repository, sourceRevision);
  const nonProducerFiles = new Set([
    "README.md", "CHANGELOG.md", "CONTRIBUTING.md", "test/conformance/README.md", "test/conformance/gateway-responses-coverage.md",
    ...["package.json", "gateway-compatibility-ci.mts", "gateway-compatibility-report.mts", "gateway-compatibility-report.test.mts",
      "gateway-compatibility-responses.mts", "gateway-compatibility-responses.test.mts",
      "gateway-compatibility-responses-terminals.mts", "gateway-compatibility-responses-terminals.test.mts",
      "gateway-claude-canary-preflight.mts", "gateway-claude-canary-preflight.test.mts"].map(name => `${tools}/${name}`),
  ]);
  const entries = git("ls-tree", "-rz", "--full-tree", sourceRevision).toString("latin1").split("\0").filter(entry => {
    const path = entry.slice(entry.indexOf("\t") + 1);
    return !path.startsWith("docs/") && !path.startsWith("openspec/") &&
      !(entry.startsWith("100644 blob ") && nonProducerFiles.has(path));
  });
  const manifest = z.looseObject({ scripts: z.record(z.string(), z.string()).optional() }).parse(json(`${tools}/package.json`));
  delete manifest.scripts?.["gateway:compatibility-report"];
  delete manifest.scripts?.["gateway:claude-canary-preflight"];
  return hash(Buffer.concat([Buffer.from(entries.join("\0"), "latin1"), Buffer.from(JSON.stringify(manifest))]));
}

function verifyResponsesEvidence(repository: string, inputRevision: string, checkoutTree: string,
  candidate: z.infer<typeof summary>["candidate"], raw: unknown, flavor: ProducerFlavor) {
  const withTerminals = flavor === "terminals" ? summaryWithTerminals.parse(raw) : undefined;
  const value = withTerminals ?? (flavor === "initial" ? summary : expandedSummary).parse(raw);
  check(isDeepStrictEqual(value.candidate, candidate) && value.build.revision === candidate.revision);
  const { git, blob, json, expected: readInventory } = candidateGit(repository, inputRevision);
  check(git("rev-parse", "--verify", `${inputRevision}^{tree}`).toString("utf8").trim() === checkoutTree);
  const expected = readInventory();
  check(expected.length === (flavor === "initial" ? 6 : 22));
  const ids = new Set(expected.map(row => row.id));
  const results = new Map(value.rows.map(row => [row.id, row]));
  check(ids.size === expected.length && value.expectedRows.length === ids.size &&
    new Set(value.expectedRows).size === ids.size && value.expectedRows.every(id => ids.has(id)) &&
    value.rows.length === ids.size && results.size === ids.size);
  const pins = { "openai-go": pinnedModule(blob("ai-gateway/go.mod").toString("utf8"), "github.com/openai/openai-go/v4"),
    "openai-node": z.object({ dependencies: z.object({ openai: clientVersion }) }).parse(json(`${tools}/package.json`)).dependencies.openai };
  const terminals = withTerminals && verifyResponsesTerminals(withTerminals.terminals, blob, pins);
  const rows = expected.map(({ id, turns }) => {
    const [, scenario, , sdk] = id.split("/");
    const sdkClient = client.parse(sdk);
    const row = results.get(id);
    check(row && row.client === sdkClient && row.clientVersion === pins[sdkClient]);
    const dir = `${fixtureRoot}/${scenario}`;
    const names = git("ls-tree", "--name-only", "-z", `${inputRevision}:${dir}`).toString("utf8").split("\0")
      .filter(name => name === "input.response.json" || isStreamingInput(name));
    const inputs = turns === 1 ? ["input.chunks.txt"] : Array.from({ length: turns }, (_, i) => `input-${i + 1}.chunks.txt`);
    check(isDeepStrictEqual(new Set(names), new Set(inputs)) && row.inputs.length === turns);
    for (const [i, name] of inputs.entries()) {
      const bytes = blob(`${dir}/${name}`);
      const frame = z.object({ type: z.literal("response.completed"), response: z.object({ status: z.literal("completed"),
        output: z.array(z.object({ type: z.string() })).optional() }) }).parse(JSON.parse(bytes.toString("utf8").trimEnd().split("\n").at(-1)!));
      check(isDeepStrictEqual(row.inputs[i], { name, sha256: hash(bytes) }));
      if (flavor !== "initial") {
        const observed = row.direct.observations[i];
        check(frame.response.output && observed && "functionCalls" in observed &&
          observed.functionCalls === frame.response.output.filter(item => item.type === "function_call").length);
      }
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
  return { rows, ...(terminals && { terminals }) };
}

export function verifyResponsesSummary(repository: string, sourceRevision: string, checkoutTree: string,
  candidate: z.infer<typeof summary>["candidate"], raw: unknown) {
  return verifyResponsesEvidence(repository, sourceRevision, checkoutTree, candidate, raw, "initial").rows;
}

function actionLines(log: string, step: ReturnType<typeof namedStep>, action: string) {
  check(step?.conclusion === "success" && step.started_at && step.completed_at);
  const start = Date.parse(step.started_at);
  const end = Date.parse(step.completed_at);
  const lines = log.split("\n").flatMap(line => {
    const space = line.indexOf(" ");
    const at = Math.floor(Date.parse(line.slice(0, space)) / 1000) * 1000;
    return at >= start && at <= end ? [line.slice(space + 1).replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "").trimEnd()] : [];
  });
  const marker = `##[group]Run ${action}`;
  const from = lines.indexOf(marker);
  check(from >= 0 && from === lines.lastIndexOf(marker));
  return lines.slice(from + 1);
}

function jobReceipt(log: string, checkout: ReturnType<typeof namedStep>, upload: ReturnType<typeof namedStep>, attempt: number) {
  const checkoutLines = actionLines(log, checkout, checkoutAction);
  const command = "[command]/usr/bin/git log -1 --format=%H";
  const line = checkoutLines.indexOf(command);
  check(line >= 0 && line === checkoutLines.lastIndexOf(command));
  const checkoutRevision = revision.parse(checkoutLines[line + 1]);
  const fetchPrefix = `[command]/usr/bin/git -c protocol.version=2 fetch --no-tags --prune --no-recurse-submodules --depth=1 origin +${checkoutRevision}:refs/remotes/pull/`;
  const pullRefs = checkoutLines.slice(0, line).flatMap(message => {
    const match = message.startsWith(fetchPrefix) && /^([1-9]\d*)\/merge$/.exec(message.slice(fetchPrefix.length));
    return match ? [positive.parse(Number(match[1]))] : [];
  });
  check(pullRefs.length <= 1);
  const uploadLines = actionLines(log, upload, uploadAction);
  const name = `gateway-recorded-responses-${checkoutRevision}-${attempt}`;
  const [digest] = z.tuple([sha256]).parse(uploadLines.flatMap(value => {
    const prefix = "SHA256 digest of uploaded artifact is ";
    return value.startsWith(prefix) ? [value.slice(prefix.length)] : [];
  }));
  const [id] = z.tuple([z.string().regex(/^[1-9]\d*$/)]).parse(uploadLines.flatMap(value => {
    const prefix = `Artifact ${name} successfully finalized. Artifact ID `;
    return value.startsWith(prefix) ? [value.slice(prefix.length)] : [];
  }));
  return { checkoutRevision, name, digest, artifactId: positive.parse(Number(id)), pullRequest: pullRefs[0] };
}

export function responsesReport(repository: string, ci: ReturnType<typeof publicAttempt>, producers = reviewedProducers): ResponsesReport {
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
  if (run.conclusion === "cancelled") return missing("blocked", "workflow-cancelled");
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
  if (!isDeepStrictEqual(run.head_repository, run.repository)) return missing("evidence-unavailable", "untrusted-head-repository");
  if (run.event === "push" && run.head_branch !== "main") return missing("evidence-unavailable", "ineligible-push-ref");
  try {
    const checkout = namedStep(job, `Run ${checkoutAction}`);
    check(job?.conclusion === "success" && checkout?.conclusion === "success" && checkout.started_at && checkout.completed_at &&
      replay.started_at && at && Date.parse(run.run_started_at) <= Date.parse(checkout.started_at) &&
      Date.parse(checkout.started_at) <= Date.parse(checkout.completed_at) && Date.parse(checkout.completed_at) <= Date.parse(replay.started_at) &&
      Date.parse(replay.started_at) <= Date.parse(at) && upload?.conclusion === "success" && upload.started_at && upload.completed_at &&
      Date.parse(at) <= Date.parse(upload.started_at) && Date.parse(upload.started_at) <= Date.parse(upload.completed_at));
    const { checkoutRevision, artifactId, name, digest, pullRequest } = jobReceipt(ci.jobLog(job.id).toString("utf8"), checkout, upload, run.run_attempt);
    let tested: ReturnType<typeof ci.responsesCheckout>;
    try { tested = ci.responsesCheckout(checkoutRevision, pullRequest); }
    catch { return missing("evidence-unavailable", "checkout-attribution-unverified"); }
    const { inputRevision, tree: checkoutTree, testedMerge } = tested;
    let flavor: ProducerFlavor | undefined;
    try {
      const localTree = candidateGit(repository, inputRevision).git("rev-parse", "--verify", `${inputRevision}^{tree}`).toString("utf8").trim();
      if (localTree !== checkoutTree) return missing("evidence-unavailable", "checkout-attribution-unverified");
      flavor = producers[responsesProducerFingerprint(repository, inputRevision)];
    } catch { return missing("evidence-unavailable", "tested-checkout-unavailable"); }
    if (!flavor || (testedMerge && flavor !== "terminals")) return missing("evidence-unavailable", "unreviewed-producer");
    const artifact = ci.artifact(artifactId);
    check(artifact.id === artifactId && artifact.name === name && artifact.digest === `sha256:${digest}` &&
      Date.parse(artifact.created_at) >= Date.parse(upload.started_at) && Date.parse(artifact.created_at) <= Date.parse(upload.completed_at) &&
      artifact.workflow_run.id === run.id && artifact.workflow_run.head_sha === run.head_sha && artifact.workflow_run.head_repository_id === run.repository.id);
    const evidence = withZip(ci.download(artifact), (entries, file) => {
      check(isDeepStrictEqual(entries, ["evidence.json"]));
      return verifyResponsesEvidence(repository, inputRevision, checkoutTree, { revision: checkoutRevision,
        runID: String(run.id), attempt: String(run.run_attempt), event: run.event }, JSON.parse(file("evidence.json").toString("utf8")), flavor);
    });
    return responsesReportSchema.parse({ ...base, status: "passed", limitation: null, evidenceKind, checkoutRevision, checkoutTree,
      ...(testedMerge && { testedMerge }), artifact: { id: artifactId, sha256: digest }, expectedRows: evidence.rows.length, ...evidence });
  } catch {
    return missing("evidence-unavailable", "archive-or-candidate-verification-failed");
  }
}
