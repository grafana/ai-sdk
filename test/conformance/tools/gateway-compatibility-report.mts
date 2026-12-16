import { resolve } from "node:path";
import { parseArgs } from "node:util";
import { z } from "zod";
import { attemptEvidence, positive, revision, sha256, workflowConclusion } from "./gateway-compatibility-ci.mts";
import { preview } from "./gateway-compatibility-preview.mts";

const status = z.enum(["passed", "failed", "blocked", "not-run", "evidence-unavailable"]);
const version = z.string().regex(/^v?\d+\.\d+\.\d+(?:-[a-z0-9.-]+)?$/);
const id = z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9_./-]*$/);
const count = z.number().int().nonnegative();
const recording = z.strictObject({ model: z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9.-]{0,99}$/), mode: z.enum(["unary", "stream"]),
  acquisitionClient: z.enum(["openai-node", "anthropic-node"]), acquisitionVersion: version, acquisitionSha256: sha256,
  nativeCredentialRole: z.enum(["api-key", "bearer"]) });
const rowShape = z.strictObject({ id, scenario: id, client: z.enum(["openai-go", "openai-node", "anthropic-go", "anthropic-node"]),
  clientVersion: version.nullable(), api: z.enum(["openai-chat-completions", "anthropic-messages"]), nativeProvider: z.enum(["openai-compatible", "anthropic"]),
  status, runnerOutcome: z.enum(["passed", "failed", "not-executed"]), invoked: z.boolean(),
  failedStage: z.enum(["setup", "client-invocation", "native-request", "sdk-outcome", "cleanup"]).nullable(),
  nativeRequests: count.nullable(), recording: recording.nullable() });

export const reportSchema = z.strictObject({ schemaVersion: z.literal(1),
  target: z.strictObject({ evidenceKind: z.literal("recorded-replay"), host: z.literal("platform-test-host"), routeScope: z.literal("namespace"),
    inboundCredentialRole: z.literal("test-host-bearer") }),
  runId: positive, attempt: positive, jobId: positive.nullable(), event: z.enum(["push", "pull_request", "merge_group"]),
  startedAt: z.iso.datetime(), workflowConclusion, sourceRevision: revision, checkoutRevision: revision.nullable(), checkoutTree: revision.nullable(),
  verifiedAt: z.iso.datetime().nullable(), stepConclusion: z.enum(["success", "failure", "cancelled", "skipped", "absent"]),
  artifact: z.strictObject({ id: positive, sha256 }).nullable(),
  status, selection: z.enum(["full-lane", "filtered"]).nullable(), expectedRows: count.nullable(),
  limitations: z.array(z.string()), rows: z.array(rowShape),
});

type Report = z.infer<typeof reportSchema>;

export function generateReport(repository: string, evidence: ReturnType<typeof attemptEvidence>): Report {
  const { runId, attempt, jobId, event, sourceRevision, startedAt, workflowConclusion, verifiedAt, stepConclusion, artifact } = evidence;
  const base = { schemaVersion: 1, target: { evidenceKind: "recorded-replay", host: "platform-test-host", routeScope: "namespace",
    inboundCredentialRole: "test-host-bearer" }, runId, attempt, jobId, event, sourceRevision, startedAt, workflowConclusion,
    verifiedAt, stepConclusion, artifact } as const;
  const withoutRows = (reason: string): Report => reportSchema.parse({ ...base, status: evidence.missingStatus, selection: null,
    checkoutRevision: null, checkoutTree: null, expectedRows: null, limitations: [reason], rows: [] });
  if (!evidence.artifact) return withoutRows(evidence.missingReason);

  try {
    return evidence.read(file => {
      const bytes = file("report.json");
      if (!bytes) throw new Error("inbound report missing");
      const { candidate } = z.object({ candidate: z.object({ revision }) }).parse(JSON.parse(bytes.toString("utf8")));
      const envelope = evidence.projection(candidate.revision, bytes);
      const value = preview(repository, "report.json", bytes, Buffer.from(JSON.stringify(envelope)), { readRow: file, verifyRecording: true });
      if (!value.ci || value.lane !== "inbound") throw new Error("inbound report could not bind to candidate");
      const rows = value.rows.map(row => ({ id: row.id, scenario: row.scenario, client: row.client,
        clientVersion: row.invoked ? row.clientVersion : null, api: row.inboundAPI,
        nativeProvider: row.inboundAPI === "anthropic-messages" ? "anthropic" : "openai-compatible",
        status: row.outcome === "passed" ? (value.completePass ? "passed" : "evidence-unavailable") : row.outcome === "failed" ? "failed" :
          (stepConclusion !== "success" && row.failedStage === "setup" ? "blocked" : "not-run"),
        runnerOutcome: row.outcome, invoked: row.invoked, failedStage: row.failedStage,
        nativeRequests: row.evidence?.nativeRequests ?? null, recording: row.evidence?.recording ?? null,
      }));
      return reportSchema.parse({ ...base, status: value.completePass ? "passed" : evidence.missingStatus, rows,
        checkoutRevision: envelope.checkoutRevision, checkoutTree: envelope.checkoutTree,
        selection: value.scope, expectedRows: value.expectedCount, limitations: value.limitations });
    });
  } catch {
    return withoutRows("archive-or-candidate-verification-failed");
  }
}

export function markdown(value: Report) {
  const { runId, attempt, jobId, event, sourceRevision, checkoutRevision, checkoutTree, artifact, verifiedAt, rows } = value;
  const repo = "https://github.com/grafana/ai-sdk";
  const run = `${repo}/actions/runs/${runId}/attempts/${attempt}`;
  return [
    `# Gateway compatibility report (v${value.schemaVersion})`, "",
    "This report is evidence for one CI attempt, not a product support matrix.", "",
    `- [Build & Test run ${runId}, attempt ${attempt}](${run}) (${event}), started ${value.startedAt}: **${value.workflowConclusion}**. ${jobId === null ? "No matching Gateway job" : `[Gateway job ${jobId}](${repo}/actions/runs/${runId}/job/${jobId})`}.`,
    `- Candidate: [\`${sourceRevision}\`](${repo}/commit/${sourceRevision}). Checkout: ${checkoutRevision ? `\`${checkoutRevision}\` (tree \`${checkoutTree}\`)` : "not verified"}.`,
    `- Report target: recorded replay on the isolated platform test host, namespace route, with a test-host bearer. Evidence selection: ${value.selection ?? "not verified"}.`,
    `- Replay step: **${value.stepConclusion}**${verifiedAt ? `, finished ${verifiedAt}` : ""}. Replay report status: **${value.status}**.`,
    `- Row evidence: ${rows.length} reconciled / ${value.expectedRows ?? "unknown"} selected. Archive: ${artifact ? `ID ${artifact.id}, SHA-256 \`${artifact.sha256}\`` : "unavailable"}.`,
    ...value.limitations.map(reason => `- Limitation: ${reason}.`), "",
    "Recorded replay is offline. The acquisition SDK and digest describe the earlier official recording, not live inference in this attempt.", "",
    "| Workflow and setup | Replay client/pin | Inbound API / native provider | Mode / model | Native credential / requests | Official acquisition (earlier) | Result |",
    "| --- | --- | --- | --- | --- | --- | --- |",
    ...rows.map(row => {
      const fixture = `${repo}/tree/${sourceRevision}/test/conformance/testdata/inbound/${row.scenario}`;
      const observed = row.recording;
      const acquisition = observed ? `${observed.acquisitionClient} ${observed.acquisitionVersion}, [\`${observed.acquisitionSha256}\`](${fixture}/recording.json)` : "unverified";
      return `| [${row.scenario}](${fixture}) | ${row.client} ${row.clientVersion ?? "unverified"} | ${row.api} / ${row.nativeProvider} | ${observed ? `${observed.mode} / ${observed.model}` : "unverified"} | ${observed?.nativeCredentialRole ?? "unverified"} / ${row.nativeRequests ?? "unverified"} | ${acquisition} | ${row.status} (runner: ${row.runnerOutcome}${row.failedStage ? `, ${row.failedStage}` : ""}; invoked: ${row.invoked ? "yes" : "no"}) |`;
    }), "",
    "## Outside this evidence", "",
    "- Unlisted combinations are untested by this report, not unsupported. A refusal check would demonstrate rejection only; no refusal rows are admitted here.",
    "- Responses needs its own verified evidence. A namespace replay with a run-owned CA would not establish catalog-route, production TLS, or deployed behavior.",
    "- No synthetic controls, imported fixtures, real-agent execution, manual demos, packaged deployment, or live-provider runs are reported as passes.", "",
  ].join("\n");
}

function main() {
  try {
    const { values } = parseArgs({ options: { run: { type: "string" }, attempt: { type: "string" }, format: { type: "string" } } });
    const format = z.enum(["json", "markdown", "schema"]).parse(values.format ?? "markdown");
    if (format === "schema" && !values.run && !values.attempt) {
      process.stdout.write(`${JSON.stringify(z.toJSONSchema(reportSchema), null, 2)}\n`);
      return;
    }
    if (format === "schema" || !/^\d+$/.test(values.run ?? "") || !/^\d+$/.test(values.attempt ?? "")) throw new Error();
    const report = generateReport(resolve(import.meta.dirname, "../../.."), attemptEvidence(Number(values.run), Number(values.attempt)));
    process.stdout.write(format === "json" ? `${JSON.stringify(report, null, 2)}\n` : markdown(report));
  } catch {
    console.error("Cannot report Gateway compatibility: use --run ID --attempt NUMBER for a completed public Build & Test attempt, or --format schema.");
    process.exitCode = 1;
  }
}

if (import.meta.main) main();
