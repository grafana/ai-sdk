import assert from "node:assert/strict";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { compareMountedMessage, loadCapturedInbound } from "./gateway-captured-replay.mts";

const root = dirname(import.meta.dirname);

test("enrolled Anthropic captures retain their ten native exchanges and named gaps", () => {
  const captures = loadCapturedInbound(root);
  const names = ["messages-thinking-tool-loop", "messages-prompt-cache-tool-loop", "chat-on-claude-tool-loop",
    "responses-on-claude-tool-loop", "messages-invalid-request-error", "messages-image-input"];
  const batch = captures.filter(c => names.includes(c.plan.name));
  assert.deepEqual(batch.map(c => c.plan.name), names);
  assert.equal(batch.reduce((count, c) => count + c.fixture.responses.length, 0), 10);
  assert.deepEqual(batch.filter(c => c.knownGap).map(c => c.knownGap), [1302, 1305, 1308]);
  const error = batch.find(c => c.plan.name === "messages-invalid-request-error");
  assert.equal(error?.fixture.http?.[0]?.status, 400);
  assert.ok(error?.fixture.http?.[0]?.headers?.["request-id"]);
});

test("enrolled OpenAI captures retain six exchanges and named gaps", () => {
  const captures = loadCapturedInbound(root).filter(c => c.plan.backend.provider === "openai");
  assert.equal(captures.length, 4);
  assert.equal(captures.reduce((count, c) => count + c.fixture.responses.length, 0), 6);
  assert.deepEqual(captures.filter(c => c.knownGap).map(c => c.knownGap), [1349, 1348, 1330]);
  const error = captures.find(c => c.plan.name === "openai-chat-invalid-request-error");
  assert.equal(error?.fixture.http?.[0]?.status, 400);
  assert.ok(error?.fixture.http?.[0]?.headers?.["x-request-id"]);
});

test("enrolled Vertex captures include eight model exchanges and no OAuth requests", () => {
  const captures = loadCapturedInbound(root).filter(c => c.plan.backend.provider === "vertex");
  assert.equal(captures.length, 4);
  assert.equal(captures.reduce((count, c) => count + c.fixture.responses.length, 0), 8);
  assert.deepEqual(captures.filter(c => c.knownGap).map(c => c.knownGap), [1302, 1305]);
  assert.equal(captures.filter(c => c.plan.mode === "direct").length, 2);
  for (const c of captures) {
    assert.ok(c.requests.every(request => request.path.endsWith(":streamRawPredict")), "expected only native model requests");
    assert.ok(c.requests.every(request => !request.headers.authorization && !request.headers["x-api-key"]));
  }
});

test("malformed capture HTTP metadata fails before opening a replay listener", t => {
  const isolated = mkdtempSync(join(tmpdir(), "capture-metadata-test-"));
  t.after(() => rmSync(isolated, { recursive: true, force: true }));
  const suite = "anthropic-first-run";
  for (const subtree of ["recording-cases", "inbound-captures"]) mkdirSync(join(isolated, "testdata", subtree), { recursive: true });
  cpSync(join(root, "testdata", "recording-cases", suite + ".yaml"), join(isolated, "testdata", "recording-cases", suite + ".yaml"));
  const copy = join(isolated, "testdata", "inbound-captures", suite);
  cpSync(join(root, "testdata", "inbound-captures", suite), copy, { recursive: true });
  const manifest = join(copy, "messages-image-input", "recording.json");
  const metadata = JSON.parse(readFileSync(manifest, "utf8"));
  metadata.http[0].status = 204;
  writeFileSync(manifest, JSON.stringify(metadata));
  assert.throws(() => loadCapturedInbound(isolated), /capture HTTP status differs/);
  metadata.http[0].status = 200;
  metadata.http[0].headers["content-type"] = "text/plain";
  writeFileSync(manifest, JSON.stringify(metadata));
  assert.throws(() => loadCapturedInbound(isolated), /capture HTTP media type differs/);
});

test("the cache gap does not excuse an unrelated stop sequence change", () => {
  const capture = loadCapturedInbound(root).find(c => c.knownGap === 1305);
  const native = capture?.sdk[1]?.result;
  assert.ok(native && "content" in native);
  const mounted = { ...native, model: "public/conformance" };
  compareMountedMessage(native, mounted, 1305);
  assert.throws(() => compareMountedMessage(native, { ...mounted, stop_sequence: "unexpected" }, 1305), /Messages envelope or ordered content differs/);
});
