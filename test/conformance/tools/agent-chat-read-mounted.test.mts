import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { startMountedChatRead } from "./gateway-agent-chat-read-host.mts";
import { chatReadDone, chatReadPassed, chatReadPrompt, createChatReadWorkspace } from "./gateway-agent-chat-read.mts";
import { openCodeReadModel, openCodeReadTool, openCodeWrongMarkerControl } from "./gateway-agent-opencode.mts";
import { piReadModel, piReadTool } from "./gateway-agent-pi.mts";
import { command } from "./gateway-command.mts";

const gateway = resolve(import.meta.dirname, "../../../ai-gateway");

test("scripted HTTP controls on the mounted catalog (no coding-agent invocation)", { timeout: 360_000 }, async t => {
  const binaries = mkdtempSync(join(tmpdir(), "gateway-agent-host-"));
  t.after(() => rmSync(binaries, { recursive: true, force: true }));
  await command("env", ["GOPROXY=off", "GOSUMDB=off", "bash", "scripts/build-command-contract.sh", binaries], { cwd: gateway, timeout: 300_000 });
  for (const control of ["success", "marker-mismatch", "call-id-mismatch", "orphan-id", "controlled-marker-mismatch"] as const) await t.test(control, async t => {
    const workspace = createChatReadWorkspace();
    const controlled = control === "controlled-marker-mismatch";
    const tool = controlled ? openCodeReadTool : piReadTool(workspace.file);
    const publicModel = controlled ? openCodeReadModel : piReadModel;
    const marker = controlled ? `gateway_marker_${randomUUID().replaceAll("-", "")}` : workspace.marker;
    const wrongMarker = controlled ? openCodeWrongMarkerControl(workspace.marker) : undefined;
    const mounted = await startMountedChatRead({ binaries, gateway, publicModel, marker, tool, wrongMarker, signal: AbortSignal.timeout(30_000) })
      .catch(error => { workspace.close(); throw error; });
    let closing: Promise<void> | undefined;
    const close = () => closing ??= mounted.close();
    t.after(async () => { try { await close(); } finally { workspace.close(); } });
    const user = { role: "user", content: chatReadPrompt };
    const tools = [{ type: "function", function: { name: "read", parameters: { type: "object", properties: { path: { type: "string" } }, required: ["path"] } } }];
    const post = (messages: unknown[]) => fetch(mounted.baseURL + "/chat/completions", {
      method: "POST", signal: AbortSignal.timeout(15_000), redirect: "error",
      headers: { authorization: `Bearer ${mounted.token}`, "content-type": "application/json" },
      body: JSON.stringify({ model: publicModel, stream: true, tools, messages }),
    });
    const offered = await post([user]);
    const firstBody = await offered.text();
    assert.equal(offered.status, 200);
    assert.doesNotMatch(firstBody, /gateway_marker_/);
    const choices = deltas(firstBody);
    const toolCalls = choices.flatMap(choice => choice.delta.tool_calls ?? []);
    const ids = toolCalls.flatMap(call => call.id ? [call.id] : []);
    assert.deepEqual(ids, [mounted.callID]);
    assert.equal(toolCalls.find(call => call.function?.name)?.function?.name, tool.name);
    const args = toolCalls.map(call => call.function?.arguments ?? "").join("");
    assert.deepEqual(JSON.parse(args), tool.arguments);
    assert.equal(choices.at(-1)?.finish_reason, "tool_calls");

    const assistantID = control === "call-id-mismatch" ? "another_call" : ids[0];
    const resultID = control === "orphan-id" ? "orphan" : assistantID;
    const fileContents = readFileSync(workspace.file, "utf8");
    const content = controlled ? openCodeWrongMarkerControl(fileContents.trimEnd()).content :
      control === "marker-mismatch" ? "incorrect_marker" : fileContents;
    const continuation = await post([user,
      { role: "assistant", content: null, tool_calls: [{ type: "function", id: assistantID, function: { name: tool.name, arguments: args } }] },
      { role: "tool", tool_call_id: resultID, content },
    ]);
    const finalBody = await continuation.text();
    assert.doesNotMatch(finalBody, /gateway_marker_/);
    await close();
    const { ingress, native } = mounted.evidence();
    assert.equal(ingress.requestCount, 2);
    assert.deepEqual(ingress.issues, []);
    if (control === "success") {
      assert.equal(continuation.status, 200);
      const final = deltas(finalBody);
      assert.equal(final.map(choice => choice.delta.content ?? "").join(""), chatReadDone);
      assert.equal(final.at(-1)?.finish_reason, "stop");
      assert.deepEqual(native, { requestCount: 2, statuses: [200, 200], issues: [] });
      assert.equal(chatReadPassed(ingress, native), true);
    } else {
      assert.doesNotMatch(finalBody, /\[DONE\]|Read complete\./);
      assert.equal(chatReadPassed(ingress, native), false);
      if (control === "orphan-id") {
        assert.equal(continuation.status, 400);
        assert.deepEqual(ingress.statuses, [200, 400]);
        assert.deepEqual(native, { requestCount: 1, statuses: [200], issues: [] });
      } else {
        assert.equal(continuation.status, 424);
        assert.deepEqual(ingress.statuses, [200, 424]);
        assert.deepEqual(native, { requestCount: 2, statuses: [200, 400], issues: [control] });
      }
    }
  });
});

interface Choice {
  delta: { content?: string; tool_calls?: { id?: string; function?: { name?: string; arguments?: string } }[] };
  finish_reason?: string;
}

function deltas(body: string): Choice[] {
  const events = body.split("\n").filter(line => line.startsWith("data: ")).map(line => line.slice(6));
  assert.equal(events.pop(), "[DONE]");
  return events.flatMap(event => JSON.parse(event).choices);
}
