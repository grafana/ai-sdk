import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { parseRequestSnapshots } from "./common.mts";
import { discoverGatewayInventory, pinnedModule } from "./gateway-conformance.mts";
import { readInventory, requiredFilter, verifyResponsesEvidence } from "./gateway-responses-ci.mts";
import { redactResponsesEvidence, responsesNativeRequests } from "./gateway-responses-inbound.mts";
import { compareResponses, observeResponses, type ResponsesCapture, type ResponsesDriver, type ResponsesLeg } from "./gateway-responses-observation.mts";
import { replayInputFiles } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const gateway = resolve(root, "../../ai-gateway");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const version = pinnedModule(readFileSync(join(gateway, "go.mod"), "utf8"), "github.com/openai/openai-go/v4");
const expected = readInventory();
const revision = "1".repeat(40);

function sampleCapture(tape: Buffer, client: ResponsesDriver, leg: ResponsesLeg): ResponsesCapture {
  const events: ResponsesCapture["events"] = tape.toString("utf8").trimEnd().split("\n").map(line => JSON.parse(line));
  const cumulative = new Map<string, string>();
  const interim = events.flatMap(event => {
    if (leg === "mounted" && "response" in event) event.response.model = "public/conformance";
    const items = "item" in event ? [event.item] : "response" in event ? event.response.output : [];
    for (const item of items) {
      if (item.type === "reasoning" && leg === "mounted") Reflect.deleteProperty(item, "encrypted_content");
    }
    if (event.type !== "response.output_text.delta" && event.type !== "response.function_call_arguments.delta" &&
        event.type !== "response.reasoning_summary_text.delta") return [];
    const partIndex = "content_index" in event ? event.content_index : "summary_index" in event ? event.summary_index : undefined;
    const key = `${event.item_id}/${partIndex ?? ""}`;
    const value = (cumulative.get(key) ?? "") + event.delta;
    cumulative.set(key, value);
    return [{ type: event.type, sequence: event.sequence_number, itemID: event.item_id, outputIndex: event.output_index,
      ...(partIndex !== undefined && { partIndex }),
      value: client === "openai-node" && event.type !== "response.reasoning_summary_text.delta" ? value : event.delta }];
  });
  const terminal = events.at(-1);
  assert.equal(terminal?.type, "response.completed");
  const final = terminal.response;
  const calls = final.output.filter(item => item.type === "function_call")
    .map(({ call_id, name, arguments: args }) => ({ call_id, name, arguments: args }));
  const text = final.output.flatMap(item => item.type === "message"
    ? item.content.flatMap(part => part.type === "output_text" ? [part.text] : []) : []).join("");
  return { events, interim, final, text, calls, wire: client === "openai-node" ? structuredClone(events) : undefined };
}

function sample() {
  const artifacts = expected.map(({ id, turns, scenario, client }, index) => {
    const dir = join(root, "openai/recorded", scenario);
    const names = replayInputFiles(dir);
    const tapes = names.map(name => readFileSync(join(dir, name)));
    const inputs = names.map((name, i) => ({ name, sha256: createHash("sha256").update(tapes[i]).digest("hex") }));
    const snapshots = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
    const projected = responsesNativeRequests(snapshots.map(snapshot => ({ ...snapshot.body as Record<string, unknown>, store: false })), tapes);
    const leg = (leg: ResponsesLeg) => ({
      transport: "https", sdkInvocations: turns, sdkRequestChecks: tapes.map(() => true), credentialMatched: true,
      native: {
        requestCount: turns, errors: [] as string[],
        requests: snapshots.map((snapshot, i) => ({
          ...snapshot, body: redactResponsesEvidence(projected[leg][i]) as Record<string, unknown>, bodyJSON: "not-for-publication",
        })),
      },
      captures: tapes.map(tape => sampleCapture(tape, client, leg)),
    });
    return {
      result: { id, scenario, client, lane: "inbound", inboundAPI: "openai-responses", nativeBackend: "openai-responses", host: "platform-test-host",
        source: "recorded", clientVersion: client === "openai-go" ? version : deps.openai, outcome: "passed", invoked: true, failedStage: null, errors: [], artifact: `inbound-${index}.json` },
      inputs, publicPath: "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/v1/responses", publicTransport: "https",
      refusals: [{ method: "POST", authenticated: false, status: 401 }, { method: "GET", authenticated: true, status: 405, allow: "POST" },
        { method: "POST", authenticated: true, status: 400, parameter: "store" }], refusalNativeRequestCount: 0,
      direct: leg("direct"), mounted: leg("mounted"), hostLogs: "not-for-publication",
    };
  });
  const vcs = [`\tbuild\tvcs.revision=${revision}`, "\tbuild\tvcs.modified=false"];
  const report = { candidate: { revision, checkoutStatus: "" }, scope: "filtered", filter: { ...requiredFilter, scenario: undefined as string | undefined },
    profiles: ["openai-responses"], expectedRows: expected.map(row => row.id), rows: artifacts.map(row => structuredClone(row.result)), errors: [] as string[],
    laneEvidence: { inbound: { pluginBuildInfo: [...vcs, "\tpath\tgithub.com/grafana/ai-sdk/ai-gateway/pkg", "\tbuild\t-race=true", "\tbuild\t-tags=gatewaytest"],
      hostBuildInfo: [...vcs, "\tpath\tgithub.com/grafana/ai-sdk/ai-gateway/test/platformhost/cmd/plugin-host", "\tbuild\t-race=true"],
      goDriverBuildInfo: [...vcs, "\tpath\tgithub.com/grafana/ai-sdk/ai-gateway/test/conformance-driver", `\tdep\tgithub.com/openai/openai-go/v4\t${version}\th1:sample`],
      pluginHostBuildMs: 123, goDriverBuildMs: 45 } },
  };
  delete report.filter.scenario;
  return { report, artifacts, readRow: (name: string) => artifacts.find(row => row.result.artifact === name) };
}

test("required Responses registration and runner discovery agree without changing default selections", () => {
  const ids = (filter: Parameters<typeof discoverGatewayInventory>[3]) => discoverGatewayInventory(root, gateway, deps, filter).rows.map(row => row.id);
  assert.deepEqual(new Set(ids(requiredFilter)), new Set(expected.map(row => row.id)));
  assert.ok(ids({ lane: "inbound" }).every(id => !id.includes("/openai-responses/")));
  assert.equal(ids({ lane: "inbound" }).length, 30);
  assert.equal(ids({ lane: "providerwire" }).length, 332);
  for (const bad of [[], [expected[0], expected[0]], [{ ...expected[0], turns: 0 }], [{ id: "providerwire/invalid", turns: 1 }]]) {
    assert.throws(() => readInventory(bad), /expected/);
  }
});

test("required Responses evidence matches unique IDs with independently observed direct and mounted turns", () => {
  const data = sample();
  data.report.rows.reverse();
  const proof = verifyResponsesEvidence({ ...data, expected, revision });
  assert.deepEqual(proof.rows.map(row => row.id), expected.map(row => row.id));
  assert.equal(proof.rows.reduce((sum, row) => sum + row.direct.nativeRequests, 0), expected.reduce((sum, row) => sum + row.turns, 0));
  assert.equal(proof.rows.reduce((sum, row) => sum + row.mounted.sdkInvocations, 0), expected.reduce((sum, row) => sum + row.turns, 0));
  assert.doesNotMatch(JSON.stringify(proof), /not-for-publication|bodyJSON|backend/);
});

test("Responses success evidence verifies a planned Node-only slice with the pinned build and both legs", () => {
  const data = sample();
  const selected = expected.filter(row => row.client === "openai-node").slice(0, 1);
  data.report.expectedRows = selected.map(row => row.id);
  data.report.rows = data.report.rows.filter(row => row.id === selected[0].id);
  const args = { ...data, revision, expected: selected };
  assert.deepEqual(verifyResponsesEvidence(args).rows.map(row => row.id), data.report.expectedRows);
  data.artifacts.find(row => row.result.id === selected[0].id)!.mounted.sdkInvocations = 0;
  assert.throws(() => verifyResponsesEvidence(args), /mounted invocation/);
});

test("required Responses evidence rejects partial, contradictory or incorrect results", async t => {
  const cases: [string, (data: ReturnType<typeof sample>) => void, RegExp][] = [
    ["wrong revision", ({ report }) => { report.candidate.revision = "wrong"; }, /clean candidate/],
    ["dirty", ({ report }) => { report.candidate.checkoutStatus = "?? extra"; }, /clean candidate/],
    ["wrong scope", ({ report }) => { report.filter.scenario = "text"; }, /scope/],
    ["empty selection", ({ report }) => { report.expectedRows = []; }, /identity set/],
    ["omitted expanded selection", ({ report }) => { report.expectedRows.pop(); }, /identity set/],
    ["duplicate selection", ({ report }) => { report.expectedRows[1] = report.expectedRows[0]; }, /identity set/],
    ["mixed profile", ({ report }) => { report.profiles.push("openai-chat"); }, /scope/],
    ["partial results", ({ report }) => { report.rows.pop(); }, /missing or duplicate/],
    ["duplicate row", ({ report }) => { report.rows[1] = report.rows[0]; }, /duplicate row/],
    ["runner canceled or cleanup failed", ({ report }) => { report.errors = ["anything"]; }, /did not complete/],
    ["no race TLS build", ({ report }) => { report.laneEvidence.inbound.pluginBuildInfo.pop(); }, /race\/TLS build/],
    ["wrong binary receipt", ({ report }) => { report.laneEvidence.inbound.hostBuildInfo = report.laneEvidence.inbound.pluginBuildInfo; }, /binary package evidence/],
    ["contradictory binary revision", ({ report }) => { report.laneEvidence.inbound.hostBuildInfo.push("\tbuild\tvcs.revision=stale"); }, /binaries do not identify/],
    ["contradictory clean receipt", ({ report }) => { report.laneEvidence.inbound.hostBuildInfo.push("\tbuild\tvcs.modified=true"); }, /binaries do not identify/],
    ["replaced SDK module", ({ report }) => { report.laneEvidence.inbound.goDriverBuildInfo.push("\t=>\tlocal\t(devel)"); }, /pinned Go SDK/],
    ["no invocation", ({ report }) => { report.rows[0].invoked = false; }, /SDK execution/],
    ["wrong client", ({ report }) => { report.rows[0].client = "openai-node"; }, /row identity/],
    ["arbitrary artifact path", ({ report }) => { report.rows[0].artifact = "../report.json"; }, /row artifact/],
    ["row artifact contradicts report", ({ artifacts }) => { artifacts[0].result.outcome = "failed"; }, /does not match report/],
    ["modified input", ({ artifacts }) => { artifacts[0].inputs[0].sha256 = "bogus"; }, /recorded inputs/],
    ["HTTP public route", ({ artifacts }) => { artifacts[0].publicTransport = "http"; }, /HTTPS route/],
    ["refusal reached native", ({ artifacts }) => { artifacts[0].refusalNativeRequestCount = 1; }, /native-zero/],
    ["wrong refusal detail", ({ artifacts }) => { artifacts[0].refusals[1].allow = "GET"; }, /native-zero/],
    ["direct missing SDK spawn", ({ artifacts }) => { artifacts[0].direct.sdkInvocations = 0; }, /direct invocation/],
    ["missing SDK request check", ({ artifacts }) => {
      artifacts.find(row => row.result.scenario === "reasoning-tool-use")!.mounted.sdkRequestChecks.pop();
    }, /SDK sent-request checks/],
    ["missing direct opaque redaction receipt", ({ artifacts }) => {
      const row = artifacts.find(row => row.result.scenario === "reasoning-tool-use")!;
      const items = row.direct.native.requests[1].body.input as Record<string, unknown>[];
      Reflect.deleteProperty(items.find(item => item.type === "reasoning")!, "encrypted_content");
    }, /native request differs/],
    ["reasoning history leaked to native", ({ artifacts }) => {
      const row = artifacts.find(row => row.result.scenario === "reasoning-tool-use")!;
      row.mounted.native.requests[1].body.input = row.direct.native.requests[1].body.input;
    }, /native request differs/],
    ["missing Node raw events", ({ artifacts }) => { artifacts.find(row => row.result.client === "openai-node")!.direct.captures[0].wire = []; }, /SDK stream evidence/],
    ["incomplete direct capture", ({ artifacts }) => { artifacts[0].direct.captures[0].final.status = "incomplete"; }, /SDK stream evidence/],
    ["dropped event with valid final response", ({ artifacts }) => { artifacts[0].direct.captures[0].events.splice(3, 1); }, /SDK stream evidence/],
    ["invalid terminal usage", ({ artifacts }) => { artifacts[0].direct.captures[0].final.usage!.total_tokens++; }, /SDK stream evidence/],
    ["wrong SDK capture despite valid row ID", ({ artifacts }) => { artifacts[0].direct.captures[0] = artifacts[1].direct.captures[0]; }, /SDK stream evidence/],
    ["both valid SDK captures come from the wrong tape", ({ artifacts }) => {
      const row = artifacts.find(row => row.result.scenario === "structured-json-output" && row.result.client === "openai-go")!;
      const text = artifacts.find(row => row.result.scenario === "simple-text" && row.result.client === "openai-go")!;
      row.direct.captures = text.direct.captures;
      row.mounted.captures = text.mounted.captures;
    }, /differs from the recorded input/],
    ["both SDK legs coalesce recorded argument fragments", ({ artifacts }) => {
      const row = artifacts.find(row => row.result.scenario === "multi-tool-chain" && row.result.client === "openai-go")!;
      const mutated = (["direct", "mounted"] as const).map(leg => {
        const capture = row[leg].captures[0];
        const index = capture.events.findIndex(event => event.type === "response.function_call_arguments.delta");
        const [first, next] = capture.events.slice(index, index + 2);
        assert.equal(first.type, "response.function_call_arguments.delta");
        assert.equal(next.type, "response.function_call_arguments.delta");
        assert.equal(first.item_id, next.item_id);
        const delta = first.delta + next.delta;
        capture.events = capture.events.toSpliced(index, 2, { ...first, delta })
          .map((event, sequence_number) => ({ ...event, sequence_number }));
        const [interim] = capture.interim;
        capture.interim = capture.interim.toSpliced(0, 2, { ...interim, value: delta })
          .map(event => ({ ...event, sequence: event.sequence > first.sequence_number ? event.sequence - 1 : event.sequence }));
        return observeResponses(capture, "openai-go", leg);
      });
      compareResponses([mutated[1]], [mutated[0]]);
    }, /SDK stream evidence differs from the recorded input/],
    ["different valid usage between legs", ({ artifacts }) => {
      const usage = artifacts[0].direct.captures[0].final.usage!;
      usage.input_tokens++;
      usage.total_tokens++;
    }, /mounted SDK stream differs/],
    ["mounted credential mismatch", ({ artifacts }) => { artifacts[0].mounted.credentialMatched = false; }, /mounted invocation/],
    ["forged native count", ({ artifacts }) => { artifacts[0].mounted.native.requests = []; }, /mounted invocation/],
    ["wrong native route", ({ artifacts }) => { artifacts[0].mounted.native.requests[0].path = "/v1/chat/completions"; }, /native request differs/],
    ["wrong native body", ({ artifacts }) => { artifacts[0].mounted.native.requests[0].body.store = true; }, /native request differs/],
    ["tool response uncorrelated", ({ artifacts }) => {
      const tool = artifacts.find(row => row.result.scenario === "tool-call")!;
      const capture = tool.direct.captures[0];
      assert.equal(capture.calls.length, 1);
      tool.direct.captures[0] = JSON.parse(JSON.stringify(capture).replaceAll(capture.calls[0].call_id, "other"));
    }, /does not correlate/],
  ];
  for (const [name, change, error] of cases) {
    await t.test(name, () => {
      const data = sample();
      change(data);
      assert.throws(() => verifyResponsesEvidence({ ...data, expected, revision }), error);
    });
  }
});

test("required Responses CLI keeps cleaning up across repeated cancellation and never publishes raw setup errors", { timeout: 15_000 }, async t => {
  const dir = mkdtempSync(join(tmpdir(), "responses-ci-cancel-test-"));
  const scratch = join(dir, "scratch");
  const marker = join(dir, "tls.pid");
  const output = join(dir, "evidence.json");
  const probe = join(dir, "cleanup.mjs");
  mkdirSync(scratch);
  writeFileSync(join(dir, "openssl"), `#!/bin/sh\necho not-for-publication >&2\nprintf '%s' "$$" > '${marker}.tmp'\nmv '${marker}.tmp' '${marker}'\nexec sleep 30\n`, { mode: 0o700 });
  writeFileSync(probe, `
    import fs from 'node:fs';
    import { syncBuiltinESMExports } from 'node:module';
    const remove = fs.rmSync;
    fs.rmSync = (path, options) => {
      if (String(path).includes('/gateway-inbound-')) process.kill(process.pid, 'SIGTERM');
      return remove(path, options);
    };
    syncBuiltinESMExports();
  `);
  const child = spawn(process.execPath, ["--import", "tsx", "--import", probe, "gateway-responses-ci.mts", output], {
    cwd: import.meta.dirname, signal: t.signal,
    env: { PATH: `${dir}:${process.env.PATH}`, HOME: process.env.HOME, TMPDIR: scratch, TSX_DISABLE_CACHE: "1",
      GITHUB_SHA: revision, GITHUB_RUN_ID: "1", GITHUB_RUN_ATTEMPT: "1", GITHUB_EVENT_NAME: "pull_request" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const exited = once(child, "close");
  let logs = "";
  for (const stream of [child.stdout, child.stderr]) stream.setEncoding("utf8").on("data", chunk => { logs += chunk; });
  try {
    while (!existsSync(marker) && child.exitCode === null && child.signalCode === null) await delay(10, undefined, { signal: t.signal });
    assert.ok(existsSync(marker), logs);
    const pid = Number(readFileSync(marker, "utf8"));
    assert.ok(pid > 0);
    assert.ok(child.kill("SIGTERM"));
    assert.deepEqual(await exited, [1, null], logs);
    assert.throws(() => process.kill(pid, 0), { code: "ESRCH" });
    const raw = readFileSync(output, "utf8");
    assert.equal(JSON.parse(raw).status, "failed");
    assert.match(raw, /replay canceled/);
    assert.doesNotMatch(raw + logs, /not-for-publication/);
    assert.deepEqual(readdirSync(scratch), []);
  } finally {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
    if (existsSync(marker)) {
      const pid = Number(readFileSync(marker, "utf8"));
      if (pid > 0) {
        try { process.kill(pid, "SIGKILL"); }
        catch (error) { if ((error as NodeJS.ErrnoException).code !== "ESRCH") throw error; }
      }
    }
    rmSync(dir, { recursive: true, force: true });
  }
});
