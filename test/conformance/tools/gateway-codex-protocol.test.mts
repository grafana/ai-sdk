import assert from "node:assert/strict";
import { existsSync, linkSync, lstatSync, readdirSync, renameSync, symlinkSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test, type TestContext } from "node:test";
import { codexPreflight } from "./gateway-codex-preflight.mts";
import { codexLimits, editReceipt, editTool, interruptPrompt, interruptText, nativeModel, nativePath, publicModel, publicPath,
  readEditPrompt, readTool, verifyCodexInterrupt, verifyCodexReadEdit, type CodexTurn, type InterruptTask, type ReadEditTask } from "./gateway-codex-protocol.mts";
import { createCodexWorkspace, type CodexWorkspace } from "./gateway-codex-workspace.mts";

const origins = { public: "http://127.0.0.1:12345", native: "https://127.0.0.1:12346" };
const message = (text: string) => ({ type: "message", role: "user", content: [{ type: "input_text", text }] });
const readEditTask: ReadEditTask = { taskID: "read-edit-task", startedAt: 1,
  completion: { taskID: "read-edit-task", type: "turn.completed", at: 100 }, reap: { taskID: "read-edit-task", at: 101, exitCode: 0 } };
const tools = [readTool, editTool].map(name => ({ type: "function", name, parameters: { type: "object", properties: {}, additionalProperties: false } }));

function workspace(t: TestContext) {
  const work = createCodexWorkspace();
  t.after(work.close);
  return work;
}

function exchange(hop: "public" | "native", body: object, frames: object[]): CodexTurn["public"] {
  const publicHop = hop === "public";
  return {
    request: {
      url: origins[hop] + (publicHop ? publicPath : nativePath), method: "POST", credentialRole: publicHop ? "caller" : "native",
      body: JSON.stringify({ model: publicHop ? publicModel : nativeModel, store: false, stream: true, ...body }),
    },
    response: { status: 200, mediaType: "text/event-stream", events: frames.map(item => JSON.stringify(item)) },
  };
}

function frames(hop: string, index: number, tool?: string, interrupted = false) {
  const responseID = `resp_${hop}_${index}`;
  const itemID = `item_${hop}_${index}`;
  const item = tool ? { id: itemID, type: "function_call", name: tool, call_id: `call_${index}`, arguments: "{}" }
    : { id: itemID, type: "message", role: "assistant", content: [{ type: "output_text", text: "Done." }] };
  return [
    { type: "response.created", response: { id: responseID, status: "in_progress", output: [] } },
    { type: "response.output_item.added", output_index: 0, item: { ...item, status: "in_progress" } },
    tool ? { type: "response.function_call_arguments.done", item_id: itemID, arguments: "{}", output_index: 0 }
      : { type: "response.output_text.delta", item_id: itemID, delta: interrupted ? interruptText : "Done.", output_index: 0, content_index: 0 },
    ...(interrupted ? [] : [
      ...(tool ? [] : [{ type: "response.output_text.done", item_id: itemID, output_index: 0, content_index: 0, text: "Done." }]),
      { type: "response.output_item.done", output_index: 0, item: { ...item, status: "completed" } },
      { type: "response.completed", response: { id: responseID, status: "completed", output: [{ ...item, status: "completed" }] } },
    ]),
  ];
}

function readEdit(work: CodexWorkspace) {
  const build = (index: number, hop: "public" | "native") => {
    const tool = [readTool, editTool][index];
    const history = [readTool, editTool].slice(0, index).flatMap((name, i) => {
      const text = i === 0 ? work.marker : editReceipt;
      return [
        { type: "function_call", call_id: `call_${i}`, id: `item_${hop}_${i}`, name, arguments: "{}" },
        { type: "function_call_output", call_id: `call_${i}`, output: hop === "public" ? [{ type: "input_text", text }] : text },
      ];
    });
    const msg = message(readEditPrompt);
    const input = [hop === "public" ? msg : { role: msg.role, content: msg.content }, ...history];
    return exchange(hop, { tools, input }, frames(hop, index, tool));
  };
  return [0, 1, 2].map(index => ({ id: `post-${index}`, taskID: "read-edit-task", publicCompletedAt: 25 * (index + 1),
    public: build(index, "public"), native: [build(index, "native")] }));
}

function interrupt() {
  const input = [message(interruptPrompt)];
  return [{ id: "interrupt-post", taskID: "task", public: exchange("public", { tools: [], input }, frames("public", 0, undefined, true)),
    native: [exchange("native", { input }, frames("native", 0, undefined, true))] }];
}

function interruptTask(): InterruptTask {
  return { taskID: "task", startedAt: 1,
    public: { turnID: "interrupt-post", acceptedAt: 150, deltaAt: 200 },
    interrupt: { taskID: "task", at: 210, signal: "SIGINT", delivered: true },
    native: { turnID: "interrupt-post", acceptedAt: 170, heldAt: 180, disconnectedAt: 230, releasedAt: 240, disposition: "peer-closed" },
    reap: { taskID: "task", at: 250, disposition: "interrupt-acknowledged" }, quietUntil: 1250 };
}

interface TestRequest {
  previous_response_id?: string;
  model: string;
  store: boolean;
  tools: { type: string; name?: string; parameters?: { properties: Record<string, unknown> } }[];
  input: { type?: string; role?: string; call_id?: string; output?: unknown; tools?: unknown; content?: unknown; extra?: unknown }[];
}

function mutateBody(turn: CodexTurn["public"], mutate: (obj: TestRequest) => void) {
  const body = JSON.parse(turn.request.body);
  mutate(body);
  turn.request.body = JSON.stringify(body);
}

void test("Codex read/edit oracle requires separate wire and disk proof", t => {
  const work = workspace(t);
  assert.deepEqual(readdirSync(work.home), []);
  assert.deepEqual(readdirSync(work.work), ["marker.txt"]);
  assert.equal(lstatSync(dirname(work.work)).mode & 0o777, 0o700);
  assert.ok(work.matches("initial"));
  const turns = readEdit(work);
  assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), "before-edit-checkpoint");
  assert.ok(work.checkBeforeEdit(turns[1].id));
  assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), "file-result");
  writeFileSync(work.file, work.edited + "extra");
  assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), "file-result");
  writeFileSync(work.file, work.edited);
  const wrongTasks: ReadEditTask[] = [
    { ...readEditTask, completion: undefined },
    { ...readEditTask, completion: { taskID: "other-task", type: "turn.completed", at: 100 } },
    { ...readEditTask, completion: { taskID: "read-edit-task", type: "turn.failed", at: 100 } },
    { ...readEditTask, completion: { taskID: "read-edit-task", type: "turn.completed", at: 60 } },
    { ...readEditTask, reap: { ...readEditTask.reap, taskID: "other-task" } },
    { ...readEditTask, reap: { ...readEditTask.reap, exitCode: 1 } },
  ];
  for (const task of wrongTasks) assert.equal(verifyCodexReadEdit(origins, turns, task, work), "task-completion");
  assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), undefined);
});

void test("Codex read/edit oracle rejects false positives", async t => {
  const cases: [string, (turns: ReturnType<typeof readEdit>, work: CodexWorkspace) => void][] = [
    ["public-attempt-count", ts => ts.push(ts[2])],
    ["native-attempt-count", ts => ts[0].native.push(ts[0].native[0])],
    ["public-endpoint-or-auth", ts => { ts[0].public.request.url += "?extra=true"; }],
    ["public-endpoint-or-auth", ts => { ts[0].public.request.method = "GET"; }],
    ["native-endpoint-or-auth", ts => { ts[0].native[0].request.credentialRole = "caller"; }],
    ["public-request-profile", ts => mutateBody(ts[0].public, b => { b.previous_response_id = "resp_prior"; })],
    ["public-request-profile", ts => mutateBody(ts[0].public, b => { b.model = "gpt-5.5"; })],
    ["public-request-profile", ts => mutateBody(ts[0].public, b => { b.store = true; })],
    ["public-request-profile", ts => { ts[0].public.request.body = "x".repeat(codexLimits.bodyBytes + 1); }],
    ["public-tools", ts => mutateBody(ts[0].public, b => { b.tools.push({ type: "web_search" }); })],
    ["public-tools", ts => mutateBody(ts[0].public, b => { b.tools[1] = { type: "custom", name: "apply_patch" }; })],
    ["public-tools", ts => mutateBody(ts[0].public, b => { b.tools[1] = b.tools[0]; })],
    ["native-tools", ts => mutateBody(ts[0].native[0], b => { assert.ok(b.tools[1].parameters); b.tools[1].parameters.properties.path = { type: "string" }; })],
    ["public-continuation", ts => mutateBody(ts[0].public, b => { b.input.push({ type: "additional_tools", tools }); })],
    ["public-continuation", ts => mutateBody(ts[1].public, b => { b.input[0].content = [{ type: "input_text", text: "Changed." }]; })],
    ["public-continuation", ts => mutateBody(ts[1].public, b => { b.input.push(message("Second prompt.")); })],
    ["public-marker-disclosed", (ts, work) => mutateBody(ts[0].public, b => { b.input.push({ ...message(work.marker), role: "developer" }); })],
    ["public-marker-disclosed", (ts, work) => mutateBody(ts[2].public, b => { b.input[2].extra = work.marker; })],
    ["native-marker-disclosed", (ts, work) => mutateBody(ts[2].native[0], b => { b.input[4].extra = work.marker; })],
    ["native-marker-disclosed", (ts, work) => { const response = ts[0].native[0].response;
      response.events = response.events.map((event, i) => i ? event : JSON.stringify({ ...JSON.parse(event), leak: work.marker })); }],
    ["public-continuation", ts => mutateBody(ts[1].public, b => { b.input[2].call_id = "item_public_0"; })],
    ["native-continuation", ts => mutateBody(ts[1].native[0], b => { b.input[2].call_id = "other-call"; })],
    ["native-continuation", ts => mutateBody(ts[1].native[0], b => { b.input[2].output = String(b.input[2].output) + "wrong marker"; })],
    ["public-continuation", ts => mutateBody(ts[2].public, b => { b.input.pop(); })],
    ["public-tool-call", ts => { ts[0].public.response.events = ts[0].public.response.events.filter(ev => !ev.includes("arguments.done")); }],
    ["native-tool-call", ts => { ts[0].native[0].response.events = ts[0].native[0].response.events.map(ev => ev.replaceAll("call_0", "item_native_0")); }],
    ["public-final-message", ts => { ts[2].public.response.events = ts[2].public.response.events.map(ev => ev.replace('"delta":"Done."', '"delta":"Different."')); }],
    ["public-final-message", ts => { ts[2].public.response.events = ts[2].public.response.events.map(ev => ev.includes('"response.output_text.done"') ? ev.replace('"text":"Done."', '"text":"Different."') : ev); }],
    ["native-final-message", ts => { ts[2].native[0].response.events = ts[2].native[0].response.events.map(ev => ev.replace('"item_id":"item_native_2"', '"item_id":"orphan"')); }],
    ["task-completion", ts => { ts[2].taskID = "other-task"; }],
    ["call-id", ts => { ts[1].native[0].response.events = ts[1].native[0].response.events.map(ev => ev.replaceAll("call_1", "other-id")); }],
    ["native-terminal", ts => { ts[2].native[0].response.events = ts[2].native[0].response.events.slice(0, -1); }],
    ["public-terminal", ts => { const res = ts[2].public.response; res.events = [...res.events, res.events.at(-1)!]; }],
    ["public-terminal", ts => { ts[2].public.response.events = ts[2].public.response.events.map(ev => ev.replace("response.completed", "response.failed")); }],
  ];
  for (const [index, [reason, mutate]] of cases.entries()) await t.test(`${index + 1} ${reason}`, tt => {
    const work = workspace(tt);
    const turns = readEdit(work);
    assert.ok(work.checkBeforeEdit(turns[1].id));
    writeFileSync(work.file, work.edited);
    mutate(turns, work);
    assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), reason);
  });
});

void test("Codex disk oracle refuses replacements, links and additional files", t => {
  const work = workspace(t);
  for (const directory of [work.work, work.home, dirname(work.work)]) {
    const sibling = join(directory, "sibling");
    writeFileSync(sibling, "other");
    assert.equal(work.matches("initial"), false);
    unlinkSync(sibling);
  }
  const shadow = join(workspace(t).work, "shadow");
  linkSync(work.file, shadow);
  assert.equal(work.matches("initial"), false);
  unlinkSync(shadow);
  renameSync(work.file, shadow);
  symlinkSync(shadow, work.file);
  assert.equal(work.matches("initial"), false);
  unlinkSync(work.file);
  writeFileSync(work.file, work.marker, { mode: 0o600 });
  assert.equal(work.matches("initial"), false);
  work.close();
  assert.equal(existsSync(dirname(work.work)), false);
});

void test("Codex read/edit checkpoint cannot be replaced after the file changes", t => {
  const work = workspace(t);
  const turns = readEdit(work);
  assert.ok(work.checkBeforeEdit(turns[0].id));
  writeFileSync(work.file, work.edited);
  assert.equal(work.checkBeforeEdit(turns[1].id), false);
  assert.equal(verifyCodexReadEdit(origins, turns, readEditTask, work), "before-edit-checkpoint");
});

void test("Codex interrupt is a held stream control, not normal completion or retry", async t => {
  const work = workspace(t);
  const turns = interrupt();
  const task = interruptTask();
  assert.equal(verifyCodexInterrupt(origins, turns, task, work), undefined);
  assert.equal(verifyCodexInterrupt({ ...origins, public: "http://localhost:12345" }, turns, task, work), "origin");
  assert.equal(verifyCodexInterrupt({ ...origins, native: "https://127.0.0.1:12345" }, turns, task, work), "origin");
  assert.equal(verifyCodexInterrupt(origins, [...turns, ...turns], task, work), "public-attempt-count");
  assert.equal(verifyCodexInterrupt(origins, [{ ...turns[0], native: [...turns[0].native, ...turns[0].native] }], task, work), "native-attempt-count");

  const cases: [string, (value: InterruptTask) => void][] = [
    ["wrong task", value => { value.interrupt.taskID = "other-task"; }],
    ["unrelated task with matching signal and reap", value => {
      value.taskID = value.interrupt.taskID = value.reap.taskID = "unrelated-task";
    }],
    ["wrong exchange", value => { value.public.turnID = "other-post"; }],
    ["early signal", value => { value.interrupt.at = value.public.deltaAt - 1; }],
    ["failed delivery", value => { value.interrupt.delivered = false; }],
    ["early release", value => { value.native.releasedAt = value.native.disconnectedAt - 1; }],
    ["native deadline", value => { value.native.disposition = "deadline"; }],
    ["route budget", value => {
      value.native.disconnectedAt += codexLimits.routeDeadlineMs;
      value.native.releasedAt += codexLimits.routeDeadlineMs;
      value.reap.at += codexLimits.routeDeadlineMs;
      value.quietUntil += codexLimits.routeDeadlineMs;
    }],
    ["deadline exit", value => { value.reap.disposition = "deadline"; }],
    ["crash", value => { value.reap.disposition = "crash"; }],
    ["short quiet window", value => { value.quietUntil--; }],
    ["overall budget", value => { value.quietUntil += codexLimits.durationMs; }],
  ];
  for (const [name, mutate] of cases) await t.test(name, () => {
    const control = interruptTask();
    mutate(control);
    assert.equal(verifyCodexInterrupt(origins, turns, control, work), "interrupt-observation");
  });

  const completed = interrupt();
  const normalFinish = JSON.stringify({ type: "response.completed" });
  completed[0].native[0].response.events = [...completed[0].native[0].response.events, normalFinish];
  assert.equal(verifyCodexInterrupt(origins, completed, task, work), "native-interrupt-stream");
  const dropped = interrupt();
  dropped[0].public.response.events = dropped[0].public.response.events.slice(0, -1);
  assert.equal(verifyCodexInterrupt(origins, dropped, task, work), "public-interrupt-stream");
  const orphan = interrupt();
  orphan[0].public.response.events = orphan[0].public.response.events.map(event => event.replace('"item_id":"item_public_0"', '"item_id":"orphan"'));
  assert.equal(verifyCodexInterrupt(origins, orphan, task, work), "public-interrupt-stream");
  const outOfOrder = interrupt();
  const [created, added, delta] = outOfOrder[0].public.response.events;
  outOfOrder[0].public.response.events = [created, delta, added];
  assert.equal(verifyCodexInterrupt(origins, outOfOrder, task, work), "public-interrupt-stream");
  const split = interrupt();
  split[0].public.response.events = [created, added, delta.replace(interruptText, interruptText.slice(0, 5)),
    delta.replace(interruptText, interruptText.slice(5))];
  assert.equal(verifyCodexInterrupt(origins, split, task, work), "public-interrupt-stream");
  writeFileSync(work.file, work.edited);
  assert.equal(verifyCodexInterrupt(origins, turns, task, work), "file-result");
});

void test("Codex preflight selects only one fixed row and cannot claim execution", async () => {
  for (const scenario of ["responses-read-edit", "responses-interrupt"]) {
    const id = `agent/${scenario}/codex`;
    const result = await codexPreflight(["--row", id]);
    assert.ok("row" in result);
    assert.equal(result.source, "offline-protocol");
    assert.equal(result.pin.version, "0.164.0");
    assert.deepEqual(result.row, { id, outcome: "not-executed", stage: "preflight", invoked: false,
      errors: ["exact-stock-tool-restriction-unverified"] });
  }
  for (const args of [[], ["--row", "https://example.invalid/private"], ["--lane", "agent"],
    ["--row", "agent/responses-read-edit/codex", "--binary", "/private/placeholder"]]) {
    assert.deepEqual(await codexPreflight(args), { error: "select-one-codex-preflight-row" });
  }
});
