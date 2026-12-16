import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs, { existsSync, fstatSync, linkSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { canaryFile, createCanaryWorkspace } from "./gateway-claude-canary-preflight.mts";

const limits = { maxNativeAttempts: 4, maxWallTimeMs: 60_000, maxSpendUsdMicros: 50_000 };
const profile = {
  version: 1,
  gatewayRevision: "a".repeat(40),
  claudeVersion: "0.0.1",
  claudeSha256: "b".repeat(64),
  catalogBaseURL: "https://grafana.example.invalid/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/canary",
  catalogModel: "canary-claude",
  nativeModel: "claude-example",
  limits,
};
const entry = fileURLToPath(new URL("./gateway-claude-canary-preflight.mts", import.meta.url));

test("manual preflight never reports a live result or echoes the proposal", async t => {
  const directory = mkdtempSync(join(tmpdir(), "canary-test-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const filename = "private-profile.json";
  const path = join(directory, filename);
  const temp = join(directory, "temp");
  mkdirSync(temp);
  const args = ["--manual", "--profile", filename];
  const cases = [
    { name: "valid", reason: "live-execution-unavailable" },
    { name: "versioned catalog ID", input: { ...profile, catalogModel: "claude-sonnet-4@20250514+test" }, reason: "live-execution-unavailable" },
    { name: "maximum public ID", input: { ...profile, catalogModel: "a".repeat(320) }, reason: "live-execution-unavailable" },
    { name: "overlong public ID", input: { ...profile, catalogModel: "a".repeat(321) }, reason: "invalid-profile" },
    { name: "no opt-in", flags: ["--profile", "missing.json"], env: { TMPDIR: join(directory, "missing") }, reason: "manual-opt-in-required" },
    { name: "CI", flags: ["--manual", "--profile", "missing.json"], env: { CI: "", TMPDIR: join(directory, "missing") }, reason: "ci-forbidden" },
    { name: "GitHub Actions", env: { GITHUB_ACTIONS: "true" }, reason: "ci-forbidden" },
    { name: "PR context", env: { GITHUB_EVENT_NAME: "pull_request_target" }, reason: "ci-forbidden" },
    { name: "no profile", flags: ["--manual"], reason: "invalid-profile" },
    { name: "no execute mode", flags: [...args, "--execute"], reason: "invalid-profile" },
    { name: "no asserted outcome", input: { ...profile, invoked: true, outcome: "passed" }, reason: "invalid-profile" },
    { name: "no credentials in profile", input: { ...profile, token: "sensitive-example" }, reason: "invalid-profile" },
    { name: "no credentials in URL", input: { ...profile, catalogBaseURL: profile.catalogBaseURL.replace("https://", "https://user:sensitive-example@") }, reason: "invalid-profile" },
    { name: "HTTPS only", input: { ...profile, catalogBaseURL: profile.catalogBaseURL.replace("https", "http") }, reason: "invalid-profile" },
    { name: "catalog only", input: { ...profile, catalogBaseURL: profile.catalogBaseURL.replace("/modelcatalogs/canary", "") }, reason: "invalid-profile" },
    { name: "no query", input: { ...profile, catalogBaseURL: `${profile.catalogBaseURL}?secret=sensitive-example` }, reason: "invalid-profile" },
    { name: "no API suffix", input: { ...profile, catalogBaseURL: `${profile.catalogBaseURL}/v1/messages` }, reason: "invalid-profile" },
    { name: "no floating pin", input: { ...profile, claudeVersion: "latest" }, reason: "invalid-profile" },
    { name: "requires binary digest", input: { ...profile, claudeSha256: "" }, reason: "invalid-profile" },
    { name: "requires candidate revision", input: { ...profile, gatewayRevision: "main" }, reason: "invalid-profile" },
    { name: "limits must allow continuations", input: { ...profile, limits: { ...limits, maxNativeAttempts: 2 } }, reason: "invalid-profile" },
    { name: "bounded time", input: { ...profile, limits: { ...limits, maxWallTimeMs: 2_147_483_648 } }, reason: "invalid-profile" },
    { name: "positive spend ceiling", input: { ...profile, limits: { ...limits, maxSpendUsdMicros: 0 } }, reason: "invalid-profile" },
    { name: "workspace unavailable", env: { TMPDIR: join(directory, "missing") }, reason: "workspace-setup" },
  ];
  for (const tc of cases) await t.test(tc.name, () => {
    writeFileSync(path, JSON.stringify(tc.input ?? profile));
    const result = spawnSync(process.execPath, [entry, ...(tc.flags ?? args)], {
      encoding: "utf8", timeout: 5_000, env: { INIT_CWD: directory, TMPDIR: temp, ...tc.env },
    });
    assert.ifError(result.error);
    const accepted = tc.reason === "live-execution-unavailable";
    assert.equal(result.status, accepted ? 0 : 1);
    assert.equal(accepted ? result.stderr : result.stdout, "");
    assert.deepEqual(JSON.parse(accepted ? result.stdout : result.stderr), {
      kind: "preflight", outcome: "not-executed", invoked: false, reason: tc.reason,
    });
    assert.deepEqual(readdirSync(temp), []);
  });
});

type Facts = Parameters<ReturnType<typeof createCanaryWorkspace>["check"]>[1];

test("checks both tool continuations and the actual edited workspace", async t => {
  const cases: { name: string; result: string; mutate?: (facts: Facts, path: string, wanted: string) => Facts }[] = [
    { name: "matching local observations", result: "matched" },
    { name: "not executed", result: "incomplete", mutate: facts => ({ ...facts, invocations: 0 }) },
    { name: "relaunch", result: "bounds", mutate: facts => ({ ...facts, invocations: 2 }) },
    { name: "retry", result: "bounds", mutate: facts => ({ ...facts, retriesOrFallbacks: 1 }) },
    { name: "auxiliary attempt exceeds cap", result: "bounds", mutate: facts => ({ ...facts, nativeAttempts: 5 }) },
    { name: "missing native attempt", result: "incomplete", mutate: facts => ({ ...facts, nativeAttempts: 2 }) },
    { name: "over deadline", result: "bounds", mutate: facts => ({ ...facts, elapsedMs: 60_001 }) },
    { name: "invalid time", result: "bounds", mutate: facts => ({ ...facts, elapsedMs: NaN }) },
    { name: "bad exit", result: "incomplete", mutate: facts => ({ ...facts, exitCode: 1 }) },
    { name: "missing edit continuation", result: "incomplete", mutate: facts => ({ ...facts, turns: facts.turns.slice(0, 2) }) },
    { name: "unobserved turn slot", result: "incomplete", mutate: facts => {
      const turns = new Array<Facts["turns"][number]>(3);
      [turns[0], turns[1]] = facts.turns;
      return { ...facts, turns };
    } },
    { name: "extra foreground turn", result: "bounds", mutate: facts => ({ ...facts, turns: [...facts.turns, facts.turns[2]] }) },
    { name: "truncated terminal", result: "incomplete", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, edit, { ...finish, completed: false }] };
    } },
    { name: "read marker mismatch", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, { ...edit, results: [{ ...edit.results[0], fileText: "unrelated\n" }] }, finish] };
    } },
    { name: "generic second turn omits tool result", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, { ...edit, results: [] }, finish] };
    } },
    { name: "unobserved tool result slot", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, edit, { ...finish, results: new Array<typeof finish.results[number]>(1) }] };
    } },
    { name: "wrong edit continuation id", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, edit, { ...finish, results: [{ id: "unrelated", ok: true }] }] };
    } },
    { name: "edit result reports an error", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, edit, { ...finish, results: [{ ...finish.results[0], ok: false }] }] };
    } },
    { name: "edit targets the wrong file", result: "continuation", mutate: facts => {
      const [read, edit, finish] = facts.turns;
      return { ...facts, turns: [read, { ...edit, calls: [{ ...edit.calls[0], file: "outside.txt" }] }, finish] };
    } },
    { name: "wrong bytes", result: "workspace-edit", mutate: (facts, path, wanted) => {
      writeFileSync(path, wanted.toUpperCase());
      return facts;
    } },
    { name: "additional file", result: "workspace-edit", mutate: (facts, path) => {
      writeFileSync(join(path, "..", "unexpected.txt"), "");
      return facts;
    } },
  ];
  for (const tc of cases) await t.test(tc.name, t => {
    const workspace = createCanaryWorkspace();
    t.after(workspace.cleanup);
    const path = join(workspace.directory, canaryFile);
    const original = readFileSync(path, "utf8");
    assert.match(original, /^[0-9a-f]{32}\n$/);
    assert.ok(!workspace.prompt.includes(original.trimEnd()));
    const facts = witness(original);
    const wanted = `checked:${original}`;
    assert.equal(workspace.check(limits, facts), "workspace-edit");
    writeFileSync(path, wanted);
    assert.equal(workspace.check(limits, tc.mutate?.(facts, path, wanted) ?? facts), tc.result);
  });
});

function witness(original: string): Facts {
  const marker = original.trimEnd();
  return {
    invocations: 1, exitCode: 0, elapsedMs: limits.maxWallTimeMs,
    nativeAttempts: limits.maxNativeAttempts, retriesOrFallbacks: 0,
    turns: [
      { results: [], calls: [{ kind: "read", id: "read-1", file: canaryFile }], stop: "tool_use", completed: true },
      { results: [{ id: "read-1", ok: true, fileText: original }],
        calls: [{ kind: "edit", id: "edit-1", file: canaryFile, before: marker, after: `checked:${marker}` }], stop: "tool_use", completed: true },
      { results: [{ id: "edit-1", ok: true }], calls: [], stop: "end_turn", completed: true },
    ],
  };
}

test("a substituted file cannot supply the edit witness", t => {
  const workspace = createCanaryWorkspace();
  t.after(workspace.cleanup);
  const outside = mkdtempSync(join(tmpdir(), "canary-outside-"));
  t.after(() => rmSync(outside, { recursive: true, force: true }));
  const path = join(workspace.directory, canaryFile);
  const original = readFileSync(path, "utf8");
  const facts = witness(original);
  const substitute = join(outside, canaryFile);
  const wanted = `checked:${original}`;
  writeFileSync(substitute, wanted);
  rmSync(path);
  writeFileSync(path, wanted);
  assert.equal(workspace.check(limits, facts), "workspace-edit");
  rmSync(path);
  symlinkSync(substitute, path);
  assert.equal(workspace.check(limits, facts), "workspace-edit");
  rmSync(path);
  linkSync(substitute, path);
  assert.equal(workspace.check(limits, facts), "workspace-edit");
});

test("a missing or substituted root cannot be verified or cleaned up", t => {
  const workspace = createCanaryWorkspace();
  const saved = `${workspace.directory}-saved`;
  t.after(() => {
    rmSync(workspace.directory, { recursive: true, force: true });
    rmSync(saved, { recursive: true, force: true });
  });
  const path = join(workspace.directory, canaryFile);
  const original = readFileSync(path, "utf8");
  const facts = witness(original);
  writeFileSync(path, `checked:${original}`);
  assert.equal(workspace.check(limits, facts), "matched");
  renameSync(workspace.directory, saved);
  assert.equal(workspace.check(limits, facts), "workspace-edit");
  symlinkSync(saved, workspace.directory);
  assert.equal(workspace.check(limits, facts), "workspace-edit");
  assert.throws(workspace.cleanup, /cleanup unverified/);
  assert.equal(existsSync(saved), true);
  assert.equal(existsSync(workspace.directory), true);
});

test("seed setup failure rolls back the directory and releases pinned descriptors", t => {
  const directory = mkdtempSync(join(tmpdir(), "canary-rollback-"));
  const previous = process.env.TMPDIR;
  process.env.TMPDIR = directory;
  const opened: number[] = [];
  const open = fs.openSync;
  t.mock.method(fs, "openSync", (...args: Parameters<typeof open>) => {
    const fd = open(...args);
    opened.push(fd);
    return fd;
  });
  t.mock.method(fs, "writeFileSync", () => { throw new Error("private seed error"); });
  syncBuiltinESMExports();
  try {
    assert.throws(createCanaryWorkspace, { message: "canary workspace setup failed" });
    assert.equal(opened.length, 2);
    for (const fd of opened) assert.throws(() => fstatSync(fd), { code: "EBADF" });
    assert.deepEqual(readdirSync(directory), []);
  } finally {
    t.mock.restoreAll();
    syncBuiltinESMExports();
    if (previous === undefined) delete process.env.TMPDIR;
    else process.env.TMPDIR = previous;
    rmSync(directory, { recursive: true, force: true });
  }
});
