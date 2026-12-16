import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync, realpathSync } from "node:fs";
import { devNull } from "node:os";
import { dirname, isAbsolute, join, relative, resolve } from "node:path";
import { isDeepStrictEqual, parseArgs } from "node:util";
import { z } from "zod";
import { inboundPins, pinnedModule, wireIdentity } from "./gateway-conformance.mts";
import { identityOnly, scope, selectRows, selector, type Identity, type Result } from "./gateway-conformance-report.mts";
import { loadChatCase, loadChatExpectation } from "./gateway-inbound-scenarios.mts";
import { inboundInventory, type InboundRow } from "./gateway-inbound.mts";
import { checkMountedMessagesExchanges, checkMountedMessagesRequests, loadMessagesCase, loadMessagesExpectation } from "./gateway-messages-fixtures.mts";
import { discoverMatrix, reconcile } from "./gateway-matrix.mts";
import { officialProfileRoot } from "./official-profile.mts";
import { replayInputFiles } from "./replay.mts";

const sha = z.string().regex(/^[0-9a-f]{40}$/);
const sha256 = z.string().regex(/^[0-9a-f]{64}$/);
const version = z.string().regex(/^v?\d+\.\d+\.\d+(?:-[a-z0-9.-]+)?$/);
const id = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9_./-]*$/);
const errors = z.array(z.string());
const positiveInt = z.number().int().positive();
const envelopeShape = z.strictObject({
  sourceRevision: sha, checkoutRevision: sha, checkoutTree: sha, reportSha256: sha256,
  runId: positiveInt, jobId: positiveInt, attempt: positiveInt, artifactId: positiveInt,
  verifiedAt: z.iso.datetime(), stepConclusion: z.enum(["success", "failure", "cancelled"]),
});

type Envelope = z.infer<typeof envelopeShape>;
const execution = z.object({ id, outcome: z.enum(["passed", "failed", "not-executed"]), invoked: z.boolean(), artifact: z.string().optional(), errors });
const inboundResult = execution.extend({
  lane: z.literal("inbound"), scenario: id, client: z.string(), clientVersion: version,
  inboundAPI: z.string(), nativeBackend: z.string(), host: z.literal("platform-test-host"), source: z.literal("recorded"),
  failedStage: z.enum(["setup", "client-invocation", "native-request", "sdk-outcome", "cleanup"]).nullable(),
  selector: z.string(),
});
const wireResult = execution.extend({
  name: id, provider: id, client: z.enum(["go", "typescript"]), stage: z.enum(["provider-setup", "execution", "comparison", "harness"]),
});
const inboundReport = z.object({
  scope: z.enum(["full-lane", "filtered"]),
  filter: z.strictObject({ lane: z.literal("inbound").optional(), id: id.optional(), scenario: id.optional(), client: id.optional(), nativeBackend: id.optional() }),
  candidate: z.object({ revision: z.union([sha, z.literal("unknown")]), checkoutStatus: z.string() }),
  laneEvidence: z.object({ inbound: z.object({
    pluginBuildInfo: z.array(z.string()).optional(), hostBuildInfo: z.array(z.string()).optional(), goDriverBuildInfo: z.array(z.string()).optional(),
  }).optional() }),
  expectedRows: z.array(id), rows: z.array(inboundResult), errors,
});
const wireReport = z.object({
  scope: z.enum(["full", "filtered"]),
  filter: z.strictObject({ scenario: z.string().optional(), client: wireResult.shape.client.optional(),
    "grafana-image": z.string().optional(), "grafana-platform": z.string().optional(), "plugin-dir": z.string().optional(), output: z.string().optional(), }),
  metadata: z.object({
    sourceRevision: sha.optional(), checkoutStatus: z.string().optional(),
    clientPackages: z.object({ "@ai-sdk/gateway": version.optional() }).optional(),
    plugin: z.object({ sourceRevision: z.union([sha, z.literal("local-unverified: development build from an unverified working tree")]),
      revisionVerified: z.boolean(), backendModules: z.string().optional() }).optional(),
    boots: z.array(z.object({ outcome: z.string() })).optional(),
  }),
  rows: z.array(wireResult), errors,
});

function parse<T extends z.ZodType>(schema: T, json: unknown, message: string): z.output<T> {
  const parsed = schema.safeParse(json);
  if (!parsed.success) throw new Error(message);
  return parsed.data;
}

function json(bytes: Buffer, message: string): unknown {
  try { return JSON.parse(bytes.toString("utf8")); }
  catch { throw new Error(message); }
}

const checkoutVerificationError = "Cannot preview evidence: Git could not verify the intended checkout.";

function runGit(repository: string, args: string[], configEnv: NodeJS.ProcessEnv) {
  const result = spawnSync("git", args, {
    cwd: repository, encoding: "utf8", maxBuffer: 4 * 1024 * 1024,
    env: { PATH: process.env.PATH, SYSTEMROOT: process.env.SYSTEMROOT,
      GIT_NO_LAZY_FETCH: "1", GIT_ALLOW_PROTOCOL: "", GIT_OPTIONAL_LOCKS: "0", GIT_TERMINAL_PROMPT: "0", ...configEnv },
  });
  return result.status === 0 ? result.stdout : undefined;
}

function verifiedCheckout(repository: string) {
  try {
    const intended = realpathSync(repository);
    const discovered = runGit(intended, ["--no-replace-objects", "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel"],
      { HOME: process.env.HOME, XDG_CONFIG_HOME: process.env.XDG_CONFIG_HOME })?.replace(/\n$/, "");
    if (discovered && isAbsolute(discovered) && realpathSync(discovered) === intended) return intended;
  } catch {
    throw new Error(checkoutVerificationError);
  }
  throw new Error(checkoutVerificationError);
}

function git(repository: string, ...args: string[]) {
  return runGit(repository, ["--git-dir=.git", "--work-tree=.", "--no-replace-objects", "-c", "core.fsmonitor=false", ...args],
    { GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: devNull })?.trimEnd();
}

function tree(repository: string, revision: string) {
  return git(repository, "rev-parse", "--verify", `${revision}^{tree}`);
}

function boundRun(repository: string, envelope: Envelope | undefined, reportBytes: Buffer, revision: string | undefined) {
  if (!envelope || envelope.checkoutRevision !== revision ||
      createHash("sha256").update(reportBytes).digest("hex") !== envelope.reportSha256 ||
      git(repository, "cat-file", "-t", envelope.sourceRevision) !== "commit" ||
      tree(repository, envelope.sourceRevision) !== envelope.checkoutTree) return null;
  if (envelope.sourceRevision === revision) return { ...envelope, binding: "same-commit" as const };
  const type = git(repository, "cat-file", "-t", envelope.checkoutRevision);
  if (type === undefined) return { ...envelope, binding: "caller-supplied-tree" as const };
  if (type !== "commit" || tree(repository, envelope.checkoutRevision) !== envelope.checkoutTree) return null;
  return { ...envelope, binding: "same-tree" as const };
}

function fixtureInventoryMatches(repository: string, source: string, lane: Identity["lane"]) {
  const paths = lane === "inbound" ? ["test/conformance/testdata/inbound"]
    : [":(glob)test/conformance/*/recorded/**", ":(glob)test/conformance/*/upstream/**"];
  return git(repository, "diff", "--quiet", "--no-ext-diff", source, "--", ...paths) !== undefined &&
    git(repository, "ls-files", "--others", "--", ...paths) === "";
}

function fixtureBytesMatch(repository: string, source: string, directory: string) {
  try {
    if (realpathSync(directory) !== directory) return false;
    const path = relative(repository, directory);
    const entries = git(repository, "ls-tree", "-rz", source, "--", path)?.split("\0").filter(Boolean);
    return !!entries?.length && entries.every(entry => {
      const match = /^100(?:644|755) blob ([a-f0-9]{40})\t(.+)$/.exec(entry);
      if (!match || !match[2].startsWith(`${path}/`)) return false;
      const file = join(repository, match[2]);
      if (realpathSync(file) !== file || !lstatSync(file).isFile()) return false;
      const bytes = readFileSync(file);
      return createHash("sha1").update(`blob ${bytes.length}\0`).update(bytes).digest("hex") === match[1];
    });
  } catch { return false; }
}

function checkoutBuild(info: string[] | undefined, revision: string | undefined) {
  return !!revision && info?.filter(line => line.startsWith("\tbuild\tvcs.revision=")).join() === `\tbuild\tvcs.revision=${revision}` &&
    info?.filter(line => line.startsWith("\tbuild\tvcs.modified=")).join() === "\tbuild\tvcs.modified=false";
}

type RowReader = (name: string) => Buffer | undefined;

function readEvidence<T extends z.ZodType>(readRow: RowReader, name: string, schema: T): z.output<T> | undefined {
  try {
    const bytes = readRow(name);
    return bytes && schema.safeParse(JSON.parse(bytes.toString("utf8"))).data;
  } catch { return undefined; }
}

function readSibling(directory: string, name: string) {
  try {
    const file = join(directory, name);
    if (!lstatSync(file).isFile()) return;
    return readFileSync(file);
  } catch { return undefined; }
}

function normalized(row: Identity, run: z.infer<typeof execution>, failedStage: Result["failedStage"]): Result {
  return { ...identityOnly(row), outcome: run.outcome, invoked: run.invoked, artifact: run.artifact, errors: run.errors, failedStage, selector: selector(row) };
}

function comparePin(expected: string | undefined, observed: string | undefined) {
  return version.safeParse(expected).success && version.safeParse(observed).success ? expected === observed : null;
}

function driverModuleVersion(info: string[] | undefined, module: string) {
  if (!info) return;
  const entries = info.flatMap((line, index) => line.startsWith(`\tdep\t${module}\t`) ? [index] : []);
  if (entries.length !== 1) return;
  const [index] = entries;
  const [, , , release, checksum] = info[index].split("\t");
  if (checksum?.startsWith("h1:") && !info[index + 1]?.startsWith("\t=>\t")) return release;
}

const messagesRoute = z.object({ requests: z.array(z.object({ path: z.string() })).nonempty() });

function checkedRecording(row: InboundRow, requests: z.infer<typeof nativeRequest>[], capture: unknown) {
  try {
    const messages = row.inboundAPI === "anthropic-messages";
    const recording = messages ? loadMessagesCase(row.tc, row.referenceVersion) : loadChatCase(row.tc, row.referenceVersion);
    if ("protocol" in recording) {
      const expected = loadMessagesExpectation(recording, row.referenceVersion);
      const first = messagesRoute.parse(Array.isArray(capture) ? capture[0] : capture);
      const prefix = first.requests[0].path.match(/^(\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+)\/v1\/messages$/)?.[1];
      if (!prefix) return;
      checkMountedMessagesRequests(requests, recording.nativeRequest);
      checkMountedMessagesExchanges(recording.config, capture, expected.capture, prefix, "public/conformance");
    } else {
      const expected = loadChatExpectation(recording, row.referenceVersion);
      if (!isDeepStrictEqual(requests, Array.isArray(expected.nativeRequest) ? expected.nativeRequest : [expected.nativeRequest]) ||
          !isDeepStrictEqual(capture, expected.capture)) return;
    }
    const { model, config, inputs } = recording;
    if (typeof model !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9.-]{0,99}$/.test(model)) return;
    return { model, mode: config.operation === "generate" ? "unary" as const : "stream" as const,
      acquisitionClient: messages ? "anthropic-node" as const : "openai-node" as const, acquisitionVersion: row.referenceVersion,
      acquisitionSha256: inputs["recording.json"], nativeCredentialRole: messages ? "api-key" as const : "bearer" as const };
  } catch { return undefined; }
}

type PreviewRow = Omit<Result, "errors" | "artifact" | "clientVersion"> & {
  clientVersion: string | null;
  pinMatched: boolean | null;
  evidence: { path: string; nativeRequests: number; recording?: NonNullable<ReturnType<typeof checkedRecording>> } | null;
};

const nativeRequest = z.object({ method: z.literal("POST"), path: z.string().startsWith("/"),
  headers: z.record(z.string(), z.string()), body: z.record(z.string(), z.unknown()) });
const chatCapture = z.object({ completed: z.literal(true), choices: z.array(z.unknown()).nonempty() });
const messagesCapture = z.object({ completed: z.literal(true), events: z.array(z.unknown()), message: z.object({}) });
const wireCapture = z.object({ chunks: z.array(z.unknown()), usage: z.array(z.unknown()) });

function capturePresent(row: Identity, expectedExchanges: number, capture: unknown) {
  if (row.lane === "providerwire") return wireCapture.safeParse(capture).success;
  const schema = row.inboundAPI === "anthropic-messages" ? messagesCapture : chatCapture;
  if (expectedExchanges === 1) return schema.safeParse(capture).success;
  return Array.isArray(capture) && capture.length === expectedExchanges && capture.every(turn => schema.safeParse(turn).success);
}

const witnessEvidence = z.object({
  requestCount: z.number().int().nonnegative(), requests: z.array(nativeRequest), capture: z.unknown().optional(),
  credentialMatched: z.unknown().optional(), credentialCheckResults: z.unknown().optional(), route: z.unknown().optional(),
});
const wireRoute = z.object({ rowID: id, provider: id });
const witness = <T extends z.ZodType>(result: T) => witnessEvidence.extend({ result });

function matchesPassingWitness(row: Identity, reportId: string, expectedExchanges: number, observed: z.infer<typeof witnessEvidence>) {
  if (observed.requestCount !== expectedExchanges || !capturePresent(row, expectedExchanges, observed.capture)) return false;
  if (row.lane === "inbound") {
    const checks = observed.credentialCheckResults;
    return observed.credentialMatched === true && Array.isArray(checks) && checks.length === observed.requestCount && checks.every(check => check === true);
  }
  const route = wireRoute.safeParse(observed.route).data;
  return route?.rowID === reportId && route.provider === row.scenario.split("/")[0];
}

function projectRows<T extends z.infer<typeof execution>>(
  planned: { identity: Identity; reportId: string; fixture: string; checkRecording?: (observed: z.infer<typeof witnessEvidence>) => ReturnType<typeof checkedRecording> }[],
  actual: T[], readRow: RowReader, prefix: "row" | "inbound",
  resultSchema: z.ZodType<T>, stage: (row: T) => Result["failedStage"], matchesPin: (row: T, identity: Identity) => PreviewRow["pinMatched"],
  matchesIdentity: (row: T, identity: Identity) => boolean,
) {
  const byId = new Map<string, T[]>();
  const links = new Set<string>();
  const duplicateLinks = new Set<string>();
  for (const row of actual) {
    const matches = byId.get(row.id) ?? [];
    matches.push(row);
    byId.set(row.id, matches);
    if (row.artifact && links.has(row.artifact)) duplicateLinks.add(row.artifact);
    if (row.artifact) links.add(row.artifact);
  }
  const inventoryErrors = reconcile(planned.map(row => ({ id: row.reportId })), actual);
  let invalidRows = 0;
  const rows = planned.flatMap(({ identity, reportId, fixture, checkRecording }): PreviewRow[] => {
    const entries = byId.get(reportId);
    if (entries?.length !== 1) return [];
    const row = entries[0];
    if (!id.safeParse(identity.id).success || !id.safeParse(identity.nativeBackend).success || !matchesIdentity(row, identity)) {
      invalidRows++;
      return [];
    }
    const failedStage = stage(row);
    const { errors: _, artifact, clientVersion, ...facts } = normalized(identity, row, failedStage);
    const pinMatched = matchesPin(row, identity);
    let evidence: PreviewRow["evidence"] = null;
    if (artifact && !duplicateLinks.has(artifact) && new RegExp(`^${prefix}-[0-9]+\\.json$`).test(artifact)) {
      const observed = readEvidence(readRow, artifact, witness(resultSchema));
      if (observed && isDeepStrictEqual(observed.result, row) && observed.requestCount === observed.requests.length) {
        const expectedExchanges = row.outcome === "passed" ? replayInputFiles(fixture).length : null;
        const acquisition = expectedExchanges !== null ? checkRecording?.(observed) : undefined;
        if (expectedExchanges === null || ((!checkRecording || acquisition) && matchesPassingWitness(identity, reportId, expectedExchanges, observed))) {
          evidence = { path: `./${artifact}`, nativeRequests: observed.requestCount, ...(acquisition && { recording: acquisition }) };
        }
      }
    }
    if ((row.outcome === "passed" && (row.errors.length > 0 || failedStage !== null)) ||
        (row.outcome !== "passed" && failedStage === null) || (row.outcome === "not-executed" && row.invoked)) invalidRows++;
    return [{ ...facts, clientVersion: pinMatched ? clientVersion : null, pinMatched, evidence }];
  });
  return { rows, inventoryErrors: inventoryErrors.length + invalidRows };
}

export function preview(checkout: string, path: string, reportBytes: Buffer, envelopeBytes?: Buffer,
  options?: { readRow: RowReader; verifyRecording: boolean }) {
  const raw = json(reportBytes, "invalid report JSON");
  const envelope = envelopeBytes && parse(envelopeShape, json(envelopeBytes, "invalid provenance JSON"), "unsupported provenance envelope");
  const inbound = inboundReport.safeParse(raw);
  const wire = wireReport.safeParse(raw);
  if (inbound.success === wire.success) throw new Error("expected one recorded inbound or standalone ProviderWire report");
  const repository = verifiedCheckout(checkout);
  const lane = inbound.success ? "inbound" : "providerwire";
  const readRow = options?.readRow ?? (name => readSibling(dirname(path), name));
  const report = inbound.data ?? wire.data!;
  const revision = inbound.success ? inbound.data.candidate.revision : wire.data!.metadata.sourceRevision;
  const checkoutStatus = inbound.success ? inbound.data.candidate.checkoutStatus : wire.data!.metadata.checkoutStatus;
  const ci = boundRun(repository, envelope, reportBytes, revision);
  const source = ci?.sourceRevision ?? "HEAD";
  if (!fixtureInventoryMatches(repository, source, lane)) throw new Error("source inventory does not match the worktree");
  const root = join(repository, "test/conformance");
  const readPin = (file: string) => git(repository, "show", `${source}:${file}`) ?? "";
  const deps = parse(z.object({ dependencies: z.record(z.string(), z.string()) }), json(Buffer.from(readPin("test/conformance/tools/package.json")), "missing candidate dependency manifest"), "invalid candidate dependency manifest").dependencies;

  let filtered: boolean;
  let buildMatched: boolean;
  let expectedCount: number;
  let projected: ReturnType<typeof projectRows>;
  if (inbound.success) {
    const { rows, filter, expectedRows, laneEvidence } = inbound.data;
    filtered = inbound.data.scope === "filtered";
    const pins = inboundPins(readPin("ai-gateway/go.mod"), deps);
    const planned = selectRows(inboundInventory(officialProfileRoot(root), pins), filter);
    expectedCount = planned.length;
    const build = laneEvidence.inbound;
    buildMatched = checkoutBuild(build?.pluginBuildInfo, revision) && checkoutBuild(build?.hostBuildInfo, revision) &&
      (!planned.some(row => row.client.endsWith("-go")) || checkoutBuild(build?.goDriverBuildInfo, revision));
    const checkedFixtures = new Map<string, boolean>();
    const checkRecording = (identity: InboundRow, observed: z.infer<typeof witnessEvidence>) => {
      const dir = identity.tc.dir;
      if (!checkedFixtures.has(dir)) checkedFixtures.set(dir, !!ci && fixtureBytesMatch(repository, source, dir));
      if (checkedFixtures.get(dir)) return checkedRecording(identity, observed.requests, observed.capture);
    };
    projected = projectRows(planned.map(identity => ({ identity, reportId: identity.id, fixture: identity.tc.dir,
      checkRecording: options?.verifyRecording ? (observed: z.infer<typeof witnessEvidence>) => checkRecording(identity, observed) : undefined })), rows, readRow, "inbound", inboundResult,
      row => row.failedStage, (row, identity) => {
        const reportedPin = comparePin(identity.clientVersion, row.clientVersion);
        if (reportedPin !== true) return reportedPin;
        if (row.client === "openai-go" || row.client === "anthropic-go") {
          const module = row.client === "openai-go" ? "github.com/openai/openai-go/v3" : "github.com/anthropics/anthropic-sdk-go/v2";
          return comparePin(identity.clientVersion, driverModuleVersion(build?.goDriverBuildInfo, module));
        }
        return reportedPin;
      },
      (row, identity) => row.scenario === identity.scenario && row.client === identity.client && row.inboundAPI === identity.inboundAPI &&
        row.nativeBackend === identity.nativeBackend && row.selector === selector(identity));
    if (scope(filter) !== inbound.data.scope || !isDeepStrictEqual([...expectedRows].sort(), planned.map(row => row.id).sort())) projected.inventoryErrors++;
  } else {
    const { rows, filter, metadata } = wire.data!;
    const matrix = discoverMatrix(root, filter);
    filtered = matrix.scope === "filtered";
    expectedCount = matrix.rows.length;
    const go = pinnedModule(readPin("test/conformance/go.mod"), "github.com/grafana/ai-sdk/providers/grafana");
    const node = deps["@ai-sdk/gateway"];
    buildMatched = !!revision && metadata.plugin?.sourceRevision === revision && metadata.plugin.revisionVerified &&
      checkoutBuild(metadata.plugin.backendModules?.split("\n"), revision);
    projected = projectRows(matrix.rows.map(row => ({ identity: wireIdentity(row, go, node), reportId: row.id, fixture: row.dir })), rows, readRow, "row", wireResult,
      row => row.outcome === "passed" ? null : row.stage,
      row => {
        if (row.client === "go") return ci && version.safeParse(go).success ? true : null;
        return comparePin(node, metadata.clientPackages?.["@ai-sdk/gateway"]);
      },
      (row, identity) => row.name === identity.scenario && row.provider === identity.scenario.split("/")[0] && row.client === identity.client &&
        (row.outcome !== "passed" || row.stage === "comparison"));
    if (matrix.scope !== wire.data!.scope) projected.inventoryErrors++;
  }

  const { rows } = projected;
  const counts = {
    passed: rows.filter(row => row.outcome === "passed").length,
    failed: rows.filter(row => row.outcome === "failed").length,
    notExecuted: rows.filter(row => row.outcome === "not-executed").length,
    invoked: rows.filter(row => row.invoked).length,
    nativeRequests: rows.reduce((sum, row) => sum + (row.evidence?.nativeRequests ?? 0), 0),
    evidence: rows.filter(row => row.evidence).length,
  };
  const limitations = [
    ...(!ci ? ["provenance-unverified"] : []),
    ...(ci && ci.stepConclusion !== "success" ? ["step-not-successful"] : []),
    ...(checkoutStatus !== "" ? ["checkout-not-verified-clean"] : []),
    ...(!buildMatched ? ["build-revision-unverified"] : []),
    ...(!inbound.success && !wire.data!.metadata.boots?.some(boot => boot.outcome === "ready") ? ["no-ready-boot"] : []),
    ...(filtered ? ["filtered-selection"] : []),
    ...(report.errors.length ? ["runner-errors"] : []),
    ...(projected.inventoryErrors ? ["row-reconciliation-errors"] : []),
    ...(rows.some(row => row.pinMatched === false) ? ["pin-mismatch"] : []),
    ...(rows.some(row => row.pinMatched === null) ? ["pin-unverified"] : []),
    ...(rows.some(row => (row.invoked || row.outcome === "passed") && !row.evidence) ? ["missing-or-invalid-row-evidence"] : []),
    ...(counts.passed !== expectedCount || counts.invoked !== expectedCount ? ["not-all-expected-rows-passed-and-invoked"] : []),
  ];
  return {
    schemaVersion: 1 as const, lane, scope: filtered ? "filtered" : "full-lane", expectedCount, reportedCount: report.rows.length, counts,
    reportedCheckoutRevision: sha.safeParse(revision).data ?? null, ci, limitations, completePass: limitations.length === 0, rows,
  };
}

export function markdown(value: ReturnType<typeof preview>) {
  const { lane, scope, expectedCount, reportedCount, counts, limitations, ci } = value;
  return [
    "# Gateway compatibility evidence preview", "",
    "One attempt, not a support statement. Only reconciled rows are shown; omitted combinations have no established outcome here.", "",
    `Lane: ${lane}; selection: ${scope}. ${reportedCount} reported / ${expectedCount} selected.`,
    `Reported checkout: ${value.reportedCheckoutRevision ?? "unverified"}.`,
    ...(ci ? [`Source: ${ci.sourceRevision}; tree: ${ci.checkoutTree}; binding: ${ci.binding}.`,
      `Caller-supplied CI: run ${ci.runId}, attempt ${ci.attempt}, job ${ci.jobId}, artifact ${ci.artifactId}; step ${ci.stepConclusion} at ${ci.verifiedAt}.`] : []),
    `Rows: ${counts.passed} passed, ${counts.failed} failed, ${counts.notExecuted} not executed, ${counts.invoked} invoked.`,
    `Matched evidence: ${counts.evidence} row artifacts, ${counts.nativeRequests} native requests.`,
    `Complete lane pass: ${value.completePass ? "yes" : "not established"}.`,
    ...limitations.map(reason => `- ${reason}`), "",
    "| Case / client | Pin | Inbound API / backend / host / source | Outcome / invoked | Native requests / evidence |",
    "| --- | --- | --- | --- | --- |",
    ...value.rows.map(row => `| \`${row.id}\` | ${row.clientVersion ?? (row.pinMatched === false ? "mismatch" : "unverified")} | ${row.inboundAPI} / ${row.nativeBackend} / ${row.host} / ${row.source} | ${row.outcome}${row.failedStage ? ` (${row.failedStage})` : ""} / ${row.invoked ? "yes" : "no"} | ${row.evidence ? `${row.evidence.nativeRequests} / [row](${row.evidence.path})` : "unavailable"} |`),
    "",
  ].join("\n");
}

function main() {
  try {
    const { values } = parseArgs({ options: { report: { type: "string" }, provenance: { type: "string" }, format: { type: "string" } } });
    if (!values.report || (values.format && values.format !== "json" && values.format !== "markdown")) throw new Error();
    const origin = process.env.INIT_CWD ?? process.cwd();
    const path = resolve(origin, values.report);
    const envelope = values.provenance ? readFileSync(resolve(origin, values.provenance)) : undefined;
    const value = preview(resolve(import.meta.dirname, "../../.."), path, readFileSync(path), envelope);
    process.stdout.write(values.format === "json" ? `${JSON.stringify(value, null, 2)}\n` : markdown(value));
  } catch (error) {
    console.error(error instanceof Error && error.message === checkoutVerificationError ? checkoutVerificationError :
      "Cannot preview evidence: expected a readable supported report, source inventory and optional provenance envelope; format is json or markdown.");
    process.exitCode = 1;
  }
}

if (import.meta.main) main();
