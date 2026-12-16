import { randomBytes } from "node:crypto";
import { closeSync, constants, fstatSync, lstatSync, mkdtempSync, openSync, readSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { z } from "zod";

const foregroundTurns = 3;
const catalogPath = /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/modelcatalogs\/[a-z0-9-]+$/;
const model = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$/);
const maxNativeModelLength = 256;
const maxPublicModelLength = 63 + 1 + maxNativeModelLength;
const limits = z.strictObject({
  maxNativeAttempts: z.number().int().min(foregroundTurns),
  maxWallTimeMs: z.number().int().min(1).max(2_147_483_647),
  maxSpendUsdMicros: z.number().int().positive(),
});
const profile = z.strictObject({
  version: z.literal(1),
  gatewayRevision: z.string().regex(/^[0-9a-f]{40}$/),
  claudeVersion: z.string().regex(/^\d{1,6}\.\d{1,6}\.\d{1,6}$/),
  claudeSha256: z.string().regex(/^[0-9a-f]{64}$/),
  catalogBaseURL: z.string().max(1024).refine(value => {
    const url = URL.parse(value);
    return url?.protocol === "https:" && url.href === value && !url.username && !url.password &&
      !url.search && !url.hash && value === `${url.origin}${url.pathname}` && catalogPath.test(url.pathname);
  }),
  catalogModel: model.max(maxPublicModelLength),
  nativeModel: model.max(maxNativeModelLength),
  limits,
});

type Limits = z.infer<typeof limits>;
type Call = { id: string; file: string } & ({ kind: "read" } | { kind: "edit"; before: string; after: string });
type ToolResult = { id: string; ok: boolean; fileText?: string };
type Turn = {
  results: readonly ToolResult[];
  calls: readonly Call[];
  stop: "tool_use" | "end_turn";
  completed: boolean;
};
type Capture = {
  invocations: number;
  nativeAttempts: number;
  retriesOrFallbacks: number;
  elapsedMs: number;
  exitCode: number | null;
  turns: readonly Turn[];
};

export const canaryFile = "canary-marker.txt";
const canaryPrompt = `Read ${canaryFile} with Read. Then use Edit to prefix its one line with checked: without changing the rest of the file. Finish after the edit.`;

type FileIdentity = { dev: bigint; ino: bigint };

function sameFile(a: FileIdentity, b: FileIdentity) {
  return a.dev === b.dev && a.ino === b.ino;
}

function readLimited(path: string, maxBytes: number, identity?: FileIdentity): Buffer {
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  try {
    const stat = fstatSync(fd, { bigint: true });
    if (!stat.isFile() || stat.nlink !== 1n || stat.size > BigInt(maxBytes) || (identity && !sameFile(stat, identity))) throw new Error();
    const buffer = Buffer.alloc(maxBytes + 1);
    let length = 0;
    while (length < buffer.length) {
      const n = readSync(fd, buffer, length, buffer.length - length, null);
      if (n === 0) break;
      length += n;
    }
    if (length > maxBytes) throw new Error();
    return buffer.subarray(0, length);
  } finally { closeSync(fd); }
}

function checkContinuation(read: Turn, edit: Turn, finish: Turn, marker: string) {
  if (read.stop !== "tool_use" || edit.stop !== "tool_use" || finish.stop !== "end_turn" ||
      read.results.length !== 0 || read.calls.length !== 1 || edit.results.length !== 1 || edit.calls.length !== 1 ||
      finish.results.length !== 1 || finish.calls.length !== 0) return false;
  const [readCall] = read.calls, [editCall] = edit.calls;
  const [readResult] = edit.results, [editResult] = finish.results;
  return readCall?.kind === "read" && readCall.file === canaryFile && readCall.id.length > 0 &&
    readResult?.id === readCall.id && readResult.ok === true && readResult.fileText === `${marker}\n` &&
    editCall?.kind === "edit" && editCall.file === canaryFile && editCall.id.length > 0 && editCall.id !== readCall.id &&
    editCall.before === marker && editCall.after === `checked:${marker}` && editResult?.id === editCall.id && editResult.ok === true;
}

const cleanupUnverified = new Error("canary workspace cleanup unverified");

export function createCanaryWorkspace() {
  const directory = mkdtempSync(join(tmpdir(), "gateway-canary-"));
  const path = join(directory, canaryFile);
  let rootFd: number | undefined;
  let seedFd: number | undefined;
  let cleaned = false;
  function originalDirectory() {
    if (rootFd === undefined) return false;
    const current = lstatSync(directory, { bigint: true, throwIfNoEntry: false });
    return current?.isDirectory() && sameFile(fstatSync(rootFd, { bigint: true }), current);
  }
  function cleanup() {
    if (cleaned) return;
    let verified = false;
    try {
      if (originalDirectory()) {
        rmSync(directory, { recursive: true });
        verified = true;
      }
    } catch { throw cleanupUnverified; }
    finally {
      for (const fd of [seedFd, rootFd]) {
        if (fd === undefined) continue;
        try { closeSync(fd); }
        catch { verified = false; }
      }
      seedFd = rootFd = undefined;
    }
    if (!verified) throw cleanupUnverified;
    cleaned = true;
  }
  try {
    rootFd = openSync(directory, constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW);
    const marker = randomBytes(16).toString("hex");
    const expected = Buffer.from(`checked:${marker}\n`);
    seedFd = openSync(path, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL, 0o600);
    writeFileSync(seedFd, `${marker}\n`);
    function check(bounds: Limits, facts: Capture) {
      if (!limits.safeParse(bounds).success || facts.retriesOrFallbacks !== 0 ||
          !Number.isSafeInteger(facts.nativeAttempts) || facts.nativeAttempts > bounds.maxNativeAttempts ||
          !Number.isFinite(facts.elapsedMs) || facts.elapsedMs <= 0 || facts.elapsedMs > bounds.maxWallTimeMs ||
          facts.turns.length > foregroundTurns || facts.invocations > 1) return "bounds";
      const [read, edit, finish] = facts.turns;
      if (facts.invocations !== 1 || facts.exitCode !== 0 || facts.nativeAttempts < foregroundTurns ||
          facts.turns.length !== foregroundTurns || read?.completed !== true || edit?.completed !== true ||
          finish?.completed !== true) return "incomplete";
      if (!checkContinuation(read, edit, finish, marker)) return "continuation";
      try {
        if (!originalDirectory() || seedFd === undefined) return "workspace-edit";
        const entries = readdirSync(directory);
        const seed = fstatSync(seedFd, { bigint: true });
        if (entries.length === 1 && entries[0] === canaryFile && readLimited(path, expected.length, seed).equals(expected)) return "matched";
      } catch { return "workspace-edit"; }
      return "workspace-edit";
    }
    return { directory, prompt: canaryPrompt, check, cleanup };
  } catch {
    cleanup();
    throw new Error("canary workspace setup failed");
  }
}

type PreflightReason = "manual-opt-in-required" | "ci-forbidden" | "invalid-profile" | "workspace-setup" | "workspace-cleanup" | "live-execution-unavailable";

function main() {
  function report(reason: PreflightReason) {
    const result = JSON.stringify({ kind: "preflight", invoked: false, outcome: "not-executed", reason });
    if (reason === "live-execution-unavailable") console.log(result);
    else {
      console.error(result);
      process.exitCode = 1;
    }
  }

  if (["CI", "GITHUB_ACTIONS", "GITHUB_EVENT_NAME"].some(key => process.env[key] !== undefined)) return report("ci-forbidden");
  try {
    const { values } = parseArgs({ options: { manual: { type: "boolean" }, profile: { type: "string" } } });
    if (!values.manual) return report("manual-opt-in-required");
    if (!values.profile) return report("invalid-profile");
    const path = resolve(process.env.INIT_CWD ?? process.cwd(), values.profile);
    const bytes = readLimited(path, 4096);
    if (!profile.safeParse(JSON.parse(bytes.toString("utf8"))).success) return report("invalid-profile");
  } catch { return report("invalid-profile"); }

  let workspace: ReturnType<typeof createCanaryWorkspace>;
  try { workspace = createCanaryWorkspace(); }
  catch (error) { return report(error === cleanupUnverified ? "workspace-cleanup" : "workspace-setup"); }
  try { workspace.cleanup(); }
  catch { return report("workspace-cleanup"); }
  report("live-execution-unavailable");
}

if (import.meta.main) main();
