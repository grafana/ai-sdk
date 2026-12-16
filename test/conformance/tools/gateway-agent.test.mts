import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { join, resolve } from "node:path";
import test from "node:test";
import { chatReadCatalogURL, chatReadDone, chatReadPassed, chatReadPrompt, createChatReadWorkspace, startChatReadBackend, startChatReadIngress, verifyChatReadContinuation } from "./gateway-agent-chat-read.mts";
import { codexRows, codexRelease } from "./gateway-agent-codex.mts";
import { openCodeReadRow } from "./gateway-agent-opencode.mts";
import { inspectPiRead, piReadRow, piRelease, preparePiRead } from "./gateway-agent-pi.mts";
import { reportAgentPrerequisites } from "./gateway-agent.mts";
import { discoverGatewayInventory } from "./gateway-conformance.mts";

const catalog = "http://127.0.0.1:8000/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-1/modelcatalogs/agent-read/v1";
const tools = import.meta.dirname;
const root = resolve(tools, "..");
const gateway = resolve(root, "../../ai-gateway");

const deps = JSON.parse(readFileSync(join(tools, "package.json"), "utf8")).dependencies;
const agentRows = [piReadRow, openCodeReadRow, ...codexRows];

test("only explicit agent selection loads stock profiles", () => {
  const discover = (filter: Parameters<typeof discoverGatewayInventory>[3]) => discoverGatewayInventory(root, gateway, deps, filter);
  const required = discover({});
  assert.deepEqual(required.rows.map(row => row.id), [...discover({ lane: "providerwire" }).rows, ...discover({ lane: "inbound" }).rows].map(row => row.id));
  assert.equal(required.agent.length, 0);
  assert.throws(() => discover({ id: "agent/chat-read-marker/unknown" }), /no rows matched/);
  assert.deepEqual(discover({ lane: "agent" }).rows, agentRows);
  assert.deepEqual(discover({ lane: "agent", client: "codex" }).rows.map(row => row.id), [
    "agent/responses-read-edit/codex", "agent/responses-interrupt/codex",
  ]);
  assert.equal(codexRelease.version, "0.164.0");
  assert.ok(codexRows.every(row => row.inboundAPI === "openai-responses" && row.nativeBackend === "openai-responses"));
  for (const row of agentRows) {
    assert.throws(() => discover({ client: row.client }), /no rows matched/);
    assert.throws(() => discover({ lane: "inbound", id: row.id }), /no rows matched/);
    assert.deepEqual(discover({ id: row.id }).rows, [row]);
  }
});

test("missing agent prerequisites never invoke or publish an artifact", async t => {
  async function checkSelection(select: string[], profiles: typeof agentRows, withoutGit: boolean, scope: string) {
    const rows: unknown[] = [];
    const run = await reportAgentPrerequisites(profiles, new AbortController().signal, row => { rows.push(row); });
    assert.deepEqual(run.errors, []);
    assert.deepEqual(rows, profiles.map(profile => ({ ...profile, selector: `--row ${profile.id}`, failedStage: "prerequisite",
      outcome: "not-executed", invoked: false, errors: ["verified stock client, runtime, and confined launcher are not available"] })));

    const workspace = createChatReadWorkspace();
    try {
      const output = join(workspace.root, "results");
      let env: NodeJS.ProcessEnv | undefined;
      if (withoutGit) {
        const home = join(workspace.root, "home");
        const gitConfig = join(home, ".gitconfig");
        mkdirSync(home, { mode: 0o700 });
        writeFileSync(gitConfig, "[invalid-synthetic-config\n", { flag: "wx", mode: 0o600 });
        env = { PATH: home, TMPDIR: process.env.TMPDIR, HOME: home, GIT_CONFIG_GLOBAL: gitConfig };
      }
      const execution = spawnSync(process.execPath, ["--import", "tsx", join(tools, "gateway-conformance.mts"), ...select, "--output", output], {
        cwd: tools, encoding: "utf8", timeout: 10_000, env,
      });
      assert.ifError(execution.error);
      assert.equal(execution.status, 1, execution.stderr);
      const entries = readdirSync(output);
      assert.equal(entries.length, 1);
      const reportDir = join(output, entries[0]);
      assert.deepEqual(readdirSync(reportDir).sort(), ["report.json", "summary.md"]);
      const report = JSON.parse(readFileSync(join(reportDir, "report.json"), "utf8"));
      assert.equal(report.scope, scope);
      if (withoutGit) assert.deepEqual(report.candidate, { revision: "unknown", checkoutStatus: "unknown" });
      else {
        assert.match(report.candidate.revision, /^[0-9a-f]{40}$/);
        assert.equal(typeof report.candidate.checkoutStatus, "string");
        assert.notEqual(report.candidate.checkoutStatus, "unknown");
      }
      assert.deepEqual(report.expectedRows, profiles.map(profile => profile.id));
      assert.deepEqual(report.rows, rows);
      assert.deepEqual(report.errors, profiles.map(profile => `client never invoked: ${profile.id}`));
      assert.deepEqual(report.laneEvidence, {});
    } finally { workspace.close(); }
  }

  for (const profile of agentRows) {
    await t.test(profile.id, () => checkSelection(["--row", profile.id], [profile], profile.client === "codex", "filtered"));
  }
  await t.test("combined prerequisite-only lane", () => checkSelection(["--lane", "agent"], agentRows, true, "full-lane"));
});

test("Pi recipe uses only fresh files and the fixed catalog Chat profile", () => {
  const workspace = createChatReadWorkspace();
  const another = createChatReadWorkspace();
  try {
    assert.notEqual(workspace.marker, another.marker);
    assert.equal(readFileSync(workspace.file, "utf8"), workspace.marker + "\n");
    const launch = preparePiRead(workspace, catalog, "glsa_synthetic-key");
    assert.equal(piRelease.entrypoint, "dist/bundle/cli.js");
    assert.equal(piRelease.version, piReadRow.clientVersion);
    assert.equal(launch.cwd, workspace.cwd);
    assert.deepEqual(Object.keys(launch.env).sort(), ["GRAFANA_AI_GATEWAY_TOKEN", "HOME", "PI_CODING_AGENT_DIR", "TMPDIR", "XDG_CACHE_HOME",
      "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"]);
    assert.ok(Object.entries(launch.env).filter(([key]) => key !== "GRAFANA_AI_GATEWAY_TOKEN").every(([, value]) => value.startsWith(workspace.root + "/")));
    assert.deepEqual(readdirSync(launch.env.PI_CODING_AGENT_DIR).sort(), ["models.json", "settings.json"]);
    assert.deepEqual(readdirSync(launch.cwd), ["note.txt"]);
    assert.deepEqual(launch.tool, { name: "read", arguments: { path: workspace.file } });
    assert.equal(launch.args[launch.args.indexOf("--tools") + 1], "read");
    assert.equal(launch.args[launch.args.indexOf("--model") + 1], "grafana-ai-gateway/pi-read");
    for (const option of ["--no-session", "--offline", "--no-context-files", "--no-mcp", "--no-extensions", "--no-skills"]) assert.ok(launch.args.includes(option));
    const raw = readFileSync(join(launch.env.PI_CODING_AGENT_DIR, "models.json"), "utf8");
    assert.doesNotMatch(raw, /glsa_synthetic-key|gateway_marker_/);
    assert.doesNotMatch(launch.args.join(" "), /glsa_synthetic-key|gateway_marker_/);
    const { providers } = JSON.parse(raw);
    assert.deepEqual(Object.keys(providers), ["grafana-ai-gateway"]);
    const config = providers["grafana-ai-gateway"];
    assert.equal(config.apiKey, "$GRAFANA_AI_GATEWAY_TOKEN");
    assert.equal(config.api, "openai-completions");
    assert.equal(config.baseUrl, catalog);
    assert.equal(config.models[0].id, "pi-read");
    assert.deepEqual(config.models[0].input, ["text"]);
    assert.equal(config.models[0].reasoning, false);
    assert.equal(launch.args.at(-1), chatReadPrompt);
    for (const invalid of [`${catalog}/`, `${catalog}?`, catalog.replace("127.0.0.1", "192.0.2.1"), catalog.replace(/\/modelcatalogs\/agent-read/, "")]) {
      assert.throws(() => chatReadCatalogURL(invalid), /loopback catalog Chat base URL/);
    }
  } finally {
    workspace.close();
    another.close();
  }
  assert.equal(existsSync(workspace.root), false);
  assert.equal(existsSync(another.root), false);
});

test("Pi 1.8.0 JSON success requires a completed read, terminal text and settlement", () => {
  const callID = "call_fixture";
  const start = { type: "agent_start" };
  const read = { type: "tool_execution_start", toolCallId: callID, toolName: "read" };
  const end = { ...read, type: "tool_execution_end", isError: false };
  const final = { type: "agent_end", willRetry: false, messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: chatReadDone }] }] };
  const settle = { type: "agent_settled", aborted: false };
  const inspect = (events: unknown[], code = 0, signal: NodeJS.Signals | null = null) =>
    inspectPiRead({ stdout: events.map(event => JSON.stringify(event) + "\n").join(""), code, signal }, callID);
  assert.equal(inspect([start, read, end, final, settle]), "completed");
  assert.equal(inspect([start, read, end, { ...final, messages: [{ role: "assistant", stopReason: "error" }] }, settle]), "model-error");
  assert.equal(inspect([start, read, end, final]), "invalid");
  assert.equal(inspect([start, read, { ...end, toolCallId: "other" }, final, settle]), "invalid");
  assert.equal(inspect([start, read, { ...end, isError: true }, final, settle]), "invalid");
  assert.equal(inspect([start, read, end, final, { ...settle, aborted: true }]), "invalid");
  assert.equal(inspect([start, read, end, { ...final, willRetry: true }, settle]), "invalid");
  assert.equal(inspect([start, read, end, final, settle], 1), "invalid");
  assert.equal(inspect([start, read, end, final, settle], 0, "SIGTERM"), "invalid");
  assert.equal(inspect([start, final, settle]), "invalid");
  assert.equal(inspect([]), "invalid");
});

test("continuation requires original assistant call and a tool-role marker", () => {
  const turn = { marker: "gateway_marker_fresh", callID: "call_fixture", tool: { name: "read", arguments: { path: "note.txt" } } };
  const user = { role: "user", content: chatReadPrompt };
  const call = { id: turn.callID, type: "function", function: { name: "read", arguments: '{"path":"note.txt"}' } };
  const assistant = { role: "assistant", tool_calls: [call] };
  const result = { role: "tool", tool_call_id: turn.callID, content: `1: ${turn.marker}\n` };
  assert.equal(verifyChatReadContinuation({ messages: [user, assistant, result] }, turn), undefined);
  for (const [history, issue] of [
    [[user, assistant, { ...result, content: "other" }], "marker-mismatch"],
    [[user, assistant, { ...result, content: `bad-${turn.marker}` }], "marker-mismatch"],
    [[user, assistant, { ...result, tool_call_id: "other" }], "call-id-mismatch"],
    [[user, { ...assistant, tool_calls: [{ ...call, id: "other" }] }, result], "call-id-mismatch"],
    [[user, { ...assistant, tool_calls: [{ ...call, function: { name: "read", arguments: '{}' } }] }, result], "assistant-call"],
    [[user, assistant, { role: "user", content: turn.marker }], "task-history"],
    [[{ role: "system", content: turn.marker }, user, assistant, result], "task-history"],
    [[user, assistant, result, { role: "developer", content: "Extra request" }], "task-history"],
    [[user, assistant], "task-history"],
  ] as const) assert.equal(verifyChatReadContinuation({ messages: history }, turn), issue);
});

test("native script refuses an initial HTTP request without the read tool", async () => {
  const workspace = createChatReadWorkspace();
  try {
    const backend = await startChatReadBackend({ key: "native-key", model: "native", marker: workspace.marker, tool: { name: "read", arguments: { path: workspace.file } } });
    try {
      const res = await fetch(backend.url + "/chat/completions", {
        method: "POST", headers: { authorization: "Bearer native-key" }, signal: AbortSignal.timeout(3000),
        body: JSON.stringify({ stream: true, model: "native", messages: [{ role: "user", content: chatReadPrompt }] }),
      });
      assert.equal(res.status, 400);
      assert.deepEqual(backend.evidence(), { requestCount: 1, statuses: [400], issues: ["tool-advertisement"] });
      assert.equal((await res.json() as { error: { code: string } }).error.code, "tool-advertisement");
    } finally { await backend.close(); }
  } finally { workspace.close(); }
});

test("ingress requires the exact mounted route and initial read advertisement", async () => {
  const marker = "gateway_marker_example";
  const tool = { name: "read", arguments: { path: "note.txt" } };
  const ingress = await startChatReadIngress(catalog, { token: "localhost-token", model: "public", marker, tool, signal: AbortSignal.timeout(5000) });
  try {
    const request = { method: "POST", headers: { authorization: "Bearer localhost-token" }, signal: AbortSignal.timeout(3000),
      body: JSON.stringify({ stream: true, model: "public", messages: [{ role: "user", content: chatReadPrompt }] }) };
    const missingTool = await fetch(ingress.url + "/chat/completions", request);
    assert.equal(missingTool.status, 400);
    await missingTool.text();
    const wrongRoute = await fetch(ingress.url + "/chat/completions?extra=1", request);
    assert.equal(wrongRoute.status, 404);
    await wrongRoute.text();
    assert.deepEqual(ingress.evidence(), { requestCount: 2, statuses: [], issues: ["tool-advertisement", "route"] });
  } finally { await ingress.close(); }
});

test("canceling a stalled mounted stream after headers closes the upstream response", { timeout: 5000 }, async t => {
  const upstream = createServer((_req, res) => {
    res.once("close", () => upstream.emit("response-closed"));
    res.writeHead(200, { "content-type": "text/event-stream" });
    res.write("data: partial\n\n");
  });
  upstream.listen(0, "127.0.0.1");
  await once(upstream, "listening");
  t.after(() => new Promise<void>(resolve => {
    upstream.close(() => resolve());
    upstream.closeAllConnections();
  }));
  const address = upstream.address();
  assert.ok(address && typeof address !== "string");
  const controller = new AbortController();
  const tool = { name: "read", arguments: { path: "note.txt" } };
  const ingress = await startChatReadIngress(catalog.replace(":8000", `:${address.port}`), {
    token: "localhost-token", model: "public", marker: "gateway_marker_example", tool, signal: controller.signal,
  });
  try {
    const response = await fetch(ingress.url + "/chat/completions", {
      method: "POST", headers: { authorization: "Bearer localhost-token" }, signal: AbortSignal.timeout(3000),
      body: JSON.stringify({ model: "public", stream: true, messages: [{ role: "user", content: chatReadPrompt }], tools: [{ type: "function",
        function: { name: "read", parameters: { type: "object", properties: { path: { type: "string" } } } },
      }] }),
    });
    assert.equal(response.status, 200);
    const stream = response.text();
    const closed = once(upstream, "response-closed", { signal: AbortSignal.timeout(3000) });
    controller.abort();
    await Promise.all([assert.rejects(stream, { name: "TypeError" }), closed]);
  } finally { await ingress.close(); }
  assert.deepEqual(ingress.evidence(), { requestCount: 1, statuses: [], issues: ["mounted-transport"] });
});

test("an incomplete or extra HTTP exchange cannot satisfy the Chat checkpoint", () => {
  const complete = { requestCount: 2, statuses: [200, 200], issues: [] };
  assert.equal(chatReadPassed(complete, complete), true);
  assert.equal(chatReadPassed({ ...complete, statuses: [200] }, complete), false);
  assert.equal(chatReadPassed(complete, { ...complete, requestCount: 3 }), false);
});
