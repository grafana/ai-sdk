import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { inspectOpenCodeResult, openCodeLaunch, openCodeReadProfile, prepareOpenCodeRead } from "./gateway-agent-opencode.mts";

const baseURL = "http://127.0.0.1:13001/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/agent-proof/v1";
const model = "marker-model";
const prompt = "Read note.txt and acknowledge completion.";

test("OpenCode uses the pinned stock release and one static catalog model", () => {
  assert.deepEqual(openCodeReadProfile, {
    id: "agent/chat-read-marker/opencode",
    release: {
      version: "2.5.1", platform: "linux", arch: "arm64",
      sourceRevision: "d98c6c183c72d0f9aa66108721b2a27c04936df2",
      url: "https://github.com/anomalyco/opencode/releases/download/v2.5.1/opencode-linux-arm64.tar.gz",
      size: 132_082_464,
      sha256: "6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372",
      executable: "opencode",
    },
    markerFile: "note.txt",
  });
  const launch = openCodeLaunch(baseURL, model, prompt);
  assert.deepEqual(launch.config.providers, {
    "grafana-ai-gateway": {
      name: "Grafana AI Gateway", package: "@opencode/ai/providers/openai-compatible",
      settings: { baseURL, apiKey: "{env:GRAFANA_AI_GATEWAY_TOKEN}" },
      models: { [model]: { name: model } },
    },
  });
  assert.equal(launch.configPath, "opencode/opencode.json");
  assert.equal(launch.tokenEnv, "GRAFANA_AI_GATEWAY_TOKEN");
  assert.deepEqual(launch.tool, { name: "read", arguments: { path: "note.txt" } });
  assert.deepEqual(launch.args, ["run", "--standalone", "--format", "json", "--agent", "build", "--model", `grafana-ai-gateway/${model}`, "--", prompt]);
});

test("OpenCode config requests only the pinned provider and workspace read", () => {
  const { env, config } = openCodeLaunch(baseURL, model, prompt);
  assert.deepEqual(env, { OPENCODE_DISABLE_AUTOUPDATE: "1", OPENCODE_DISABLE_MODELS_FETCH: "1", OPENCODE_CONFIG_PROJECT_DISABLE: "1" });
  assert.deepEqual(config.permissions, [
    { action: "*", resource: "*", effect: "deny" },
    { action: "read", resource: "note.txt", effect: "allow" },
  ]);
  assert.deepEqual(config.policies, [
    { action: "provider.use", resource: "*", effect: "deny" },
    { action: "provider.use", resource: "grafana-ai-gateway", effect: "allow" },
  ]);
  assert.equal(config.share, "disabled");
  assert.equal(config.automations, false);
  assert.equal(config.snapshots, false);
  assert.deepEqual(config.agents, { title: { disabled: true } });
});

test("OpenCode rejects non-catalog or non-loopback URLs and invalid selectors", () => {
  for (const url of [
    baseURL.replace("127.0.0.1", "localhost"),
    baseURL.replace("127.0.0.1", "127.0.0.1@elsewhere.test"),
    baseURL.replace("http:", "https:"),
    baseURL.replace(":13001", ":65536"),
    baseURL.replace(":13001", ""),
    baseURL.replace("/modelcatalogs/agent-proof", ""),
    baseURL + "/chat/completions",
    baseURL + "/",
    baseURL + "?token=dummy",
    baseURL + "#fragment",
    baseURL + "\n",
  ]) assert.throws(() => openCodeLaunch(url, model, prompt), /^Error: OpenCode requires a loopback catalog Chat base URL$/);
  for (const id of ["", "{env:IGNORED}", "other/model", "--help", model + "\n"]) {
    assert.throws(() => openCodeLaunch(baseURL, id, prompt), /^Error: OpenCode requires a static test model ID$/);
  }
});

test("OpenCode stages scoped config and environment in a fresh workspace without spawning", () => {
  const root = mkdtempSync(join(tmpdir(), "opencode-profile-"));
  try {
    const cwd = join(root, "workspace");
    mkdirSync(cwd, { mode: 0o700 });
    const workspace = { root, cwd };
    const token = "glsa_ephemeral-test-token";
    assert.throws(() => prepareOpenCodeRead(workspace, baseURL, model, prompt, ""), /ephemeral Gateway bearer token/);
    assert.throws(() => prepareOpenCodeRead({ root, cwd: root }, baseURL, model, prompt, token), /isolated workspace root/);
    const launch = prepareOpenCodeRead(workspace, baseURL, model, prompt, token);
    assert.equal(launch.cwd, cwd);
    assert.deepEqual(launch.args, openCodeLaunch(baseURL, model, prompt).args);
    assert.deepEqual(launch.env, {
      HOME: join(root, "home"), XDG_CONFIG_HOME: join(root, "config"), XDG_CACHE_HOME: join(root, "cache"),
      XDG_DATA_HOME: join(root, "data"), XDG_STATE_HOME: join(root, "state"), TMPDIR: join(root, "tmp"),
      OPENCODE_DISABLE_AUTOUPDATE: "1", OPENCODE_DISABLE_MODELS_FETCH: "1", OPENCODE_CONFIG_PROJECT_DISABLE: "1",
      GRAFANA_AI_GATEWAY_TOKEN: token,
    });
    const path = join(launch.env.XDG_CONFIG_HOME, "opencode", "opencode.json");
    const content = readFileSync(path, "utf8");
    assert.equal(statSync(path).mode & 0o777, 0o600);
    assert.equal(statSync(launch.env.HOME).mode & 0o777, 0o700);
    assert.equal(statSync(launch.env.XDG_CONFIG_HOME).mode & 0o777, 0o700);
    assert.ok(!content.includes(token) && !launch.args.includes(token));
    assert.deepEqual(JSON.parse(content), openCodeLaunch(baseURL, model, prompt).config);
    assert.throws(() => prepareOpenCodeRead(workspace, baseURL, model, prompt, token), /EEXIST/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

const expected = { callID: "call_read_marker", reply: "Read complete.", rejectionStatus: 424 };
const sessionID = "ses_test";
const first = "msg_read";
const second = "msg_reply";
const partTypes = { step_start: "step-start", step_finish: "step-finish", tool_use: "tool", text: "text" };
const event = (type: keyof typeof partTypes, messageID: string, fields: object = {}) => ({
  type, sessionID, part: { type: partTypes[type], sessionID, messageID, ...fields },
});
const begin = event("step_start", first);
const read = event("tool_use", first, {
  id: expected.callID, tool: "read", state: { status: "completed", input: { path: "note.txt" }, output: "marker-not-in-report" },
});
const toolFinish = event("step_finish", first, { reason: "tool-calls" });
const continuation = event("step_start", second);
const text = event("text", second, { text: "Read " });
const tail = event("text", second, { text: "complete." });
const done = event("step_finish", second, { reason: "stop" });
const markerRejected = { type: "error", sessionID, error: { type: "provider.invalid-request", status: 424, message: "payload-not-in-report" } };
const attempt = [begin, read, toolFinish, continuation];
const complete = [...attempt, text, tail, done];
const denied = [...attempt, markerRejected];
const run = (events: unknown[], exitCode: number | null = 0) => ({
  stdout: events.map(value => JSON.stringify(value)).join("\n") + "\n", exitCode, signal: null, outputIncomplete: false,
});

test("OpenCode observations retain only allowlisted outcome evidence", () => {
  assert.deepEqual(inspectOpenCodeResult(run(complete), expected), {
    outcome: "completed", stepsStarted: 2, stepsFinished: 2, completedRead: true, finalReply: true, httpError: false,
  });
  assert.deepEqual(inspectOpenCodeResult(run(denied, 1), expected), {
    outcome: "rejected", stepsStarted: 2, stepsFinished: 1, completedRead: true, finalReply: false, httpError: true,
  });
});

test("OpenCode observations accept the stock renderer's late reconciled parts", () => {
  assert.equal(inspectOpenCodeResult(run([begin, toolFinish, continuation, text, done, read, tail]), expected).outcome, "completed");
  assert.equal(inspectOpenCodeResult(run([begin, toolFinish, continuation, read, markerRejected], 1), expected).outcome, "rejected");
});

test("OpenCode observations reject incomplete or contradictory CLI evidence", async t => {
  const controls = {
    "zero exit alone": run([]),
    "missing read event": run([begin, toolFinish, continuation, text, tail, done]),
    "tool read under different ID": run([begin, { ...read, part: { ...read.part, id: "call_other" } }, ...complete.slice(2)]),
    "tool read of another file": run([begin, { ...read, part: { ...read.part, state: { status: "completed", input: { path: "wrong.txt" } } } }, ...complete.slice(2)]),
    "additional tool": run([begin, read, read, ...complete.slice(2)]),
    "mixed sessions": run([...attempt, { ...text, sessionID: "ses_other" }, tail, done]),
    "mixed steps": run([...attempt, event("text", first, { text: expected.reply }), done]),
    "missing stop": run(complete.slice(0, -1)),
    "duplicate finish": run([...complete, done]),
    "contradictory part type": run([{ ...begin, part: { ...begin.part, type: "step-finish" } }, ...complete.slice(1)]),
    "wrong finish reason": run([...complete.slice(0, -1), event("step_finish", second, { reason: "length" })]),
    "wrong final text": run([...attempt, text, event("text", second, { text: "bogus." }), done]),
    "signal": { ...run(complete), signal: "SIGTERM" },
    "nonzero success": run(complete, 1),
    "no exit status": run(complete, null),
    "capped output": { ...run(complete), outputIncomplete: true },
    "oversized output": { ...run(complete), stdout: run(complete).stdout + " ".repeat(1024 * 1024) },
    "malformed output": { ...run(complete), stdout: run(complete).stdout + "{\"raw\":\"unclosed\n" },
    "unterminated JSON line": { ...run(complete), stdout: run(complete).stdout.trimEnd() },
    "rejected but exited zero": run(denied),
    "generic client failure": run(attempt, 1),
    "wrong typed status": run([...attempt, { ...markerRejected, error: { ...markerRejected.error, status: 403 } }], 1),
    "status without a typed error": run([...attempt, { ...markerRejected, error: { status: 424 } }], 1),
    "legacy status projection": run([...attempt, { ...markerRejected, error: { ...markerRejected.error, status: undefined, data: { statusCode: 424 } } }], 1),
    "missing second CLI step": run([...attempt.slice(0, -1), markerRejected], 1),
    "error after normal finish": run([...complete, markerRejected], 1),
    "retry": run([...complete, { type: "retry", sessionID }]),
  };
  for (const [name, output] of Object.entries(controls)) {
    await t.test(name, () => assert.equal(inspectOpenCodeResult(output, expected).outcome, "invalid"));
  }
});
