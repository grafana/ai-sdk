import assert from "node:assert/strict";
import { existsSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { chatReadDone, chatReadFile, chatReadPrompt, createChatReadWorkspace, verifyChatReadContinuation } from "./gateway-agent-chat-read.mts";
import { inspectOpenCodeResult, openCodeReadEvidenceMatches, openCodeReadModel, openCodeReadRow, openCodeReadTool, openCodeRelease, openCodeWrongMarkerControl, prepareOpenCodeRead } from "./gateway-agent-opencode.mts";

const baseURL = "http://127.0.0.1:13001/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/agent-proof/v1";
const token = "glsa_ephemeral-test-token";

test("OpenCode inventory identifies the pinned Linux arm64 release", () => {
  assert.equal(openCodeReadRow.id, "agent/chat-read-marker/opencode");
  assert.equal(openCodeReadRow.clientVersion, "2.5.1");
  assert.deepEqual(openCodeRelease, {
    version: "2.5.1", platform: "linux", arch: "arm64",
    sourceRevision: "d98c6c183c72d0f9aa66108721b2a27c04936df2",
    url: "https://github.com/anomalyco/opencode/releases/download/v2.5.1/opencode-linux-arm64.tar.gz",
    size: 132_082_464,
    sha256: "6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372",
    executable: "opencode",
  });
});

test("OpenCode stages one static model and a file-scoped recipe in a fresh workspace", () => {
  const workspace = createChatReadWorkspace();
  try {
    const launch = prepareOpenCodeRead(workspace, baseURL, token);
    const { root, cwd, marker } = workspace;
    assert.equal(launch.cwd, cwd);
    assert.equal(readFileSync(workspace.file, "utf8"), marker + "\n");
    assert.equal(statSync(workspace.file).mode & 0o777, 0o400);
    assert.equal(openCodeReadModel, "opencode-read");
    assert.deepEqual(openCodeReadTool, { name: "read", arguments: { path: chatReadFile } });
    assert.deepEqual(launch.args, ["run", "--standalone", "--format", "json", "--agent", "build", "--model", "grafana-ai-gateway/opencode-read", chatReadPrompt]);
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
    for (const privateValue of [token, marker]) {
      assert.ok(!content.includes(privateValue) && !launch.args.join(" ").includes(privateValue));
    }
    assert.deepEqual(JSON.parse(content), {
      share: "disabled",
      automations: false,
      snapshots: false,
      agents: { title: { disabled: true } },
      permissions: [
        { action: "*", resource: "*", effect: "deny" },
        { action: "read", resource: chatReadFile, effect: "allow" },
      ],
      policies: [
        { action: "provider.use", resource: "*", effect: "deny" },
        { action: "provider.use", resource: "grafana-ai-gateway", effect: "allow" },
      ],
      providers: {
        "grafana-ai-gateway": {
          name: "Grafana AI Gateway", package: "@opencode/ai/providers/openai-compatible",
          settings: { baseURL, apiKey: "{env:GRAFANA_AI_GATEWAY_TOKEN}" },
          models: { "opencode-read": { name: "OpenCode Read" } },
        },
      },
    });
    assert.throws(() => prepareOpenCodeRead(workspace, baseURL, token), /EEXIST/);
  } finally { workspace.close(); }
  assert.equal(existsSync(workspace.root), false);
});

test("OpenCode declines non-catalog endpoints and missing scoped tokens before staging", () => {
  const workspace = createChatReadWorkspace();
  try {
    for (const url of [
      baseURL.replace("127.0.0.1", "localhost"),
      baseURL.replace("127.0.0.1", "127.0.0.1@elsewhere.test"),
      baseURL.replace("http:", "https:"),
      baseURL.replace(":13001", ":65536"),
      baseURL.replace("/modelcatalogs/agent-proof", ""),
      baseURL + "/chat/completions",
      baseURL + "?token=dummy",
      baseURL + "#fragment",
      baseURL + "\n",
    ]) assert.throws(() => prepareOpenCodeRead(workspace, url, token));
    assert.throws(() => prepareOpenCodeRead(workspace, baseURL, ""), /ephemeral Gateway bearer token/);
    assert.equal(existsSync(join(workspace.root, "home")), false);
  } finally { workspace.close(); }
});

const callID = "call_read_marker";
const sessionID = "ses_test";
const timestamp = 1_700_000_000_000;
const first = "msg_read";
const second = "msg_reply";
const partTypes = { step_start: "step-start", step_finish: "step-finish", tool_use: "tool", text: "text" };
const event = (type: keyof typeof partTypes, messageID: string, fields: object = {}) => ({
  type, sessionID, timestamp, part: { type: partTypes[type], sessionID, messageID, ...fields },
});
const begin = event("step_start", first);
const read = event("tool_use", first, {
  id: callID, tool: "read", state: { status: "completed", input: { path: "note.txt" }, output: "marker-not-in-report" },
});
const toolFinish = event("step_finish", first, { reason: "tool-calls" });
const continuation = event("step_start", second);
const text = event("text", second, { text: "Read " });
const tail = event("text", second, { text: "complete." });
const done = event("step_finish", second, { reason: "stop" });
const markerRejected = { type: "error", sessionID, timestamp, error: { type: "provider.invalid-request", status: 424, message: "payload-not-in-report" } };
const attempt = [begin, read, toolFinish, continuation];
const complete = [...attempt, text, tail, done];
const denied = [...attempt, markerRejected];
const run = (events: unknown[], exitCode: number | null = 0) => ({
  stdout: events.map(value => JSON.stringify(value)).join("\n") + "\n", exitCode, signal: null, outputIncomplete: false,
});

test("OpenCode observations retain only allowlisted outcome evidence", () => {
  assert.deepEqual(inspectOpenCodeResult(run(complete), callID), {
    outcome: "completed", stepsStarted: 2, stepsFinished: 2, completedRead: true, finalReply: true, httpError: false,
  });
  assert.deepEqual(inspectOpenCodeResult(run(denied, 1), callID), {
    outcome: "rejected", stepsStarted: 2, stepsFinished: 1, completedRead: true, finalReply: false, httpError: true,
  });
});

test("OpenCode observations accept the stock renderer's late reconciled parts", () => {
  assert.equal(inspectOpenCodeResult(run([begin, toolFinish, continuation, text, done, read, tail]), callID).outcome, "completed");
  assert.equal(inspectOpenCodeResult(run([begin, toolFinish, continuation, read, markerRejected], 1), callID).outcome, "rejected");
});

test("OpenCode observations reject incomplete or contradictory CLI evidence", async t => {
  const controls = {
    "zero exit alone": run([]),
    "missing read event": run([begin, toolFinish, continuation, text, tail, done]),
    "tool read under different ID": run([begin, { ...read, part: { ...read.part, id: "call_other" } }, ...complete.slice(2)]),
    "tool read of another file": run([begin, { ...read, part: { ...read.part, state: { status: "completed", input: { path: "wrong.txt" } } } }, ...complete.slice(2)]),
    "additional tool": run([begin, read, read, ...complete.slice(2)]),
    "mixed sessions": run([...attempt, { ...text, sessionID: "ses_other" }, tail, done]),
    "mixed steps": run([...attempt, event("text", first, { text: chatReadDone }), done]),
    "missing stop": run(complete.slice(0, -1)),
    "duplicate finish": run([...complete, done]),
    "contradictory part type": run([{ ...begin, part: { ...begin.part, type: "step-finish" } }, ...complete.slice(1)]),
    "success with missing timestamp": run([...complete.slice(0, -1), { ...done, timestamp: undefined }]),
    "success with string timestamp": run([...complete.slice(0, -1), { ...done, timestamp: "1700000000000" }]),
    "success with an overflowing timestamp": { ...run(complete), stdout: run(complete).stdout.replace(`"timestamp":${timestamp}`, '"timestamp":1e309') },
    "error with missing timestamp": run([...attempt, { ...markerRejected, timestamp: undefined }], 1),
    "error with string timestamp": run([...attempt, { ...markerRejected, timestamp: "1700000000000" }], 1),
    "wrong finish reason": run([...complete.slice(0, -1), event("step_finish", second, { reason: "length" })]),
    "wrong final text": run([...attempt, text, event("text", second, { text: "bogus." }), done]),
    "signal": { ...run(complete), signal: "SIGTERM" as const },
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
    await t.test(name, () => assert.equal(inspectOpenCodeResult(output, callID).outcome, "invalid"));
  }
});

test("OpenCode negative requires the seeded decoy in the pinned native Read result", () => {
  const marker = "gateway_marker_" + "1".repeat(32);
  const decoy = "gateway_marker_" + "2".repeat(32);
  const wrongMarker = openCodeWrongMarkerControl(decoy);
  assert.equal(wrongMarker.content, `Read file note.txt, lines 1-1\n1: ${decoy}`);
  const expected = { marker, callID, tool: openCodeReadTool, wrongMarker };
  const user = { role: "user", content: chatReadPrompt };
  const assistant = { role: "assistant", tool_calls: [{ type: "function", id: callID,
    function: { name: openCodeReadTool.name, arguments: JSON.stringify(openCodeReadTool.arguments) },
  }] };
  const result = { role: "tool", tool_call_id: callID, content: wrongMarker.content };
  const classify = (body: Record<string, unknown>) => verifyChatReadContinuation(body, expected);
  assert.equal(classify({ messages: [user, assistant, result] }), "controlled-marker-mismatch");
  for (const content of ["unrelated same-ID text", decoy, marker, wrongMarker.content + "\n" + marker]) {
    assert.equal(classify({ messages: [user, assistant, { ...result, content }] }), "marker-mismatch");
  }
  assert.equal(classify({ messages: [user, assistant, { ...result, content: "unrelated", metadata: { decoy } }] }), "task-history");
  assert.equal(classify({ messages: [{ ...user, content: chatReadPrompt + decoy }, assistant, result] }), "task-history");
  assert.equal(classify({ messages: [{ role: "system", content: decoy }, user, assistant, result] }), "task-history");
  const wrongCall = { ...assistant.tool_calls[0], id: "call_wrong" };
  assert.equal(classify({ messages: [user, { ...assistant, tool_calls: [wrongCall] }, { ...result, tool_call_id: "call_wrong" }] }), "call-id-mismatch");
});

test("OpenCode evidence requires independent successful and wrong-marker Chat observations", async t => {
  type Attempt = Parameters<typeof openCodeReadEvidenceMatches>[0];
  const passes = { requestCount: 2, statuses: [200, 200], issues: [] };
  const positive: Attempt = { callID, cli: run(complete), ingress: passes, native: passes };
  const controlID = "call_read_control";
  const control: Attempt = {
    callID: controlID,
    cli: run([begin, { ...read, part: { ...read.part, id: controlID } }, toolFinish, continuation, markerRejected], 1),
    ingress: { requestCount: 2, statuses: [200, 424], issues: [] },
    native: { requestCount: 2, statuses: [200, 400], issues: ["controlled-marker-mismatch"] },
  };
  assert.ok(openCodeReadEvidenceMatches(positive, control));
  const controls = {
    "local success without a native continuation": [{ ...positive, native: { ...passes, requestCount: 1 } }, control],
    "unrelated text under the right ID cannot substitute for the decoy": [positive, { ...control, native: { ...control.native, issues: ["marker-mismatch"] } }],
    "orphan ID refused at ingress only": [positive, { ...control, ingress: { ...control.ingress, statuses: [200, 400] }, native: { requestCount: 1, statuses: [200], issues: [] } }],
    "native rejection with an unrelated CLI exit": [positive, { ...control, cli: run([], 1) }],
    "attempts reuse the same ID": [positive, { ...control, callID, cli: run(denied, 1) }],
  } satisfies Record<string, [Attempt, Attempt]>;
  for (const [name, [positive, negative]] of Object.entries(controls)) {
    await t.test(name, () => assert.equal(openCodeReadEvidenceMatches(positive, negative), false));
  }
});
