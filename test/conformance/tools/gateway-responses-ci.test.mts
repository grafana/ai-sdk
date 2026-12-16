import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { parseRequestSnapshots } from "./common.mts";
import { discoverGatewayInventory, pinnedModule } from "./gateway-conformance.mts";
import { readInventory, requiredFilter, verifyResponsesEvidence } from "./gateway-responses-ci.mts";
import { replayInputFiles } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const gateway = resolve(root, "../../ai-gateway");
const deps = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies;
const version = pinnedModule(readFileSync(join(gateway, "go.mod"), "utf8"), "github.com/openai/openai-go/v4");
const expected = readInventory();
const revision = "1".repeat(40);

function sample() {
  const artifacts = expected.map(({ id, turns, scenario, client }, index) => {
    const dir = join(root, "openai/recorded", scenario);
    const inputs = replayInputFiles(dir).map(name => ({ name, sha256: createHash("sha256").update(readFileSync(join(dir, name))).digest("hex") }));
    const requests = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8")).map(snapshot => ({
      ...snapshot, body: { ...snapshot.body as Record<string, unknown>, store: false }, bodyJSON: "not-for-publication",
    }));
    const leg = (mounted: boolean) => ({
      transport: "https", sdkInvocations: turns, credentialMatched: true,
      native: { requestCount: turns, requests: structuredClone(requests), errors: [] as string[] },
      captures: requests.map((_, index) => {
        const following = (requests[index + 1]?.body as { input?: { type?: string; call_id?: string }[] })?.input ?? [];
        return {
          events: [{ type: "sample" }], interim: ["not-for-publication"], wire: [{ type: "sample" }],
          final: { status: "completed", model: mounted ? "public/conformance" : "backend", usage: { total_tokens: 57 },
            output: following.filter(item => item.type === "function_call_output").map(item => ({ type: "function_call", call_id: item.call_id }))
              .concat([{ type: "message", call_id: undefined }]) },
        };
      }),
    });
    return {
      result: { id, scenario, client, lane: "inbound", inboundAPI: "openai-responses", nativeBackend: "openai-responses", host: "platform-test-host",
        source: "recorded", clientVersion: client === "openai-go" ? version : deps.openai, outcome: "passed", invoked: true, failedStage: null, errors: [], artifact: `inbound-${index}.json` },
      inputs, publicPath: "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/v1/responses", publicTransport: "https",
      refusals: [{ method: "POST", authenticated: false, status: 401 }, { method: "GET", authenticated: true, status: 405, allow: "POST" },
        { method: "POST", authenticated: true, status: 400, parameter: "store" }], refusalNativeRequestCount: 0,
      direct: leg(false), mounted: leg(true), hostLogs: "not-for-publication",
    };
  });
  const vcs = [`\tbuild\tvcs.revision=${revision}`, "\tbuild\tvcs.modified=false"];
  const report = { candidate: { revision, checkoutStatus: "" }, scope: "filtered", filter: { ...requiredFilter, scenario: undefined as string | undefined },
    profiles: ["openai-responses"], expectedRows: expected.map(row => row.id), rows: artifacts.map(row => structuredClone(row.result)), errors: [] as string[],
    laneEvidence: { inbound: { pluginBuildInfo: [...vcs, "\tbuild\t-race=true", "\tbuild\t-tags=gatewaytest"], hostBuildInfo: [...vcs, "\tbuild\t-race=true"],
      goDriverBuildInfo: [...vcs, `\tdep\tgithub.com/openai/openai-go/v4\t${version}\th1:sample`], pluginHostBuildMs: 123, goDriverBuildMs: 45 } },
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

test("required Responses evidence rejects partial, contradictory or incorrect results", async t => {
  const cases: [string, (data: ReturnType<typeof sample>) => void, RegExp][] = [
    ["wrong revision", ({ report }) => { report.candidate.revision = "wrong"; }, /clean candidate/],
    ["dirty", ({ report }) => { report.candidate.checkoutStatus = "?? extra"; }, /clean candidate/],
    ["wrong scope", ({ report }) => { report.filter.scenario = "text"; }, /scope/],
    ["empty selection", ({ report }) => { report.expectedRows = []; }, /identity set/],
    ["duplicate selection", ({ report }) => { report.expectedRows[1] = report.expectedRows[0]; }, /identity set/],
    ["mixed profile", ({ report }) => { report.profiles.push("openai-chat"); }, /scope/],
    ["partial results", ({ report }) => { report.rows.pop(); }, /missing or duplicate/],
    ["duplicate row", ({ report }) => { report.rows[1] = report.rows[0]; }, /duplicate row/],
    ["runner canceled or cleanup failed", ({ report }) => { report.errors = ["anything"]; }, /did not complete/],
    ["no race TLS build", ({ report }) => { report.laneEvidence.inbound.pluginBuildInfo.pop(); }, /race\/TLS build/],
    ["stale binary", ({ report }) => { report.laneEvidence.inbound.hostBuildInfo[0] = "\tbuild\tvcs.revision=stale"; }, /binaries do not identify/],
    ["no invocation", ({ report }) => { report.rows[0].invoked = false; }, /SDK execution/],
    ["wrong client", ({ report }) => { report.rows[0].client = "openai-node"; }, /row identity/],
    ["arbitrary artifact path", ({ report }) => { report.rows[0].artifact = "../report.json"; }, /row artifact/],
    ["row artifact contradicts report", ({ artifacts }) => { artifacts[0].result.outcome = "failed"; }, /does not match report/],
    ["modified input", ({ artifacts }) => { artifacts[0].inputs[0].sha256 = "bogus"; }, /recorded inputs/],
    ["HTTP public route", ({ artifacts }) => { artifacts[0].publicTransport = "http"; }, /HTTPS route/],
    ["refusal reached native", ({ artifacts }) => { artifacts[0].refusalNativeRequestCount = 1; }, /native-zero/],
    ["wrong refusal detail", ({ artifacts }) => { artifacts[0].refusals[1].allow = "GET"; }, /native-zero/],
    ["direct missing SDK spawn", ({ artifacts }) => { artifacts[0].direct.sdkInvocations = 0; }, /direct invocation/],
    ["missing Node raw events", ({ artifacts }) => { artifacts.find(row => row.result.client === "openai-node")!.direct.captures[0].wire = []; }, /SDK stream evidence/],
    ["incomplete direct capture", ({ artifacts }) => { artifacts[0].direct.captures[0].final.status = "incomplete"; }, /SDK stream evidence/],
    ["mounted credential mismatch", ({ artifacts }) => { artifacts[0].mounted.credentialMatched = false; }, /mounted invocation/],
    ["forged native count", ({ artifacts }) => { artifacts[0].mounted.native.requests = []; }, /mounted invocation/],
    ["wrong native route", ({ artifacts }) => { artifacts[0].mounted.native.requests[0].path = "/v1/chat/completions"; }, /native request differs/],
    ["wrong native body", ({ artifacts }) => { artifacts[0].mounted.native.requests[0].body.store = true; }, /native request differs/],
    ["tool response uncorrelated", ({ artifacts }) => {
      const tool = artifacts.find(row => row.result.scenario === "tool-call")!;
      tool.direct.captures[0].final.output[0].call_id = "other";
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
