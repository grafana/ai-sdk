import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { appendFileSync, cpSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { checkFixtureEvidence, checkProviderInventories } from "./coverage-inventory.mts";
import { listProviderInputFiles } from "./fixture-inventory.mts";
import { messagesExpectedFile, readMessagesExpectation } from "./gateway-messages-fixtures.mts";

test("lists provider inputs recursively, including orphan directories", () => {
  const root = mkdtempSync(join(tmpdir(), "fixture-inventory-"));
  try {
    const mapped = join(root, "mapped");
    const orphan = join(root, "orphan", "nested");
    mkdirSync(mapped);
    mkdirSync(orphan, { recursive: true });
    writeFileSync(join(mapped, "input.chunks.txt"), "mapped");
    writeFileSync(join(orphan, "input-1.chunks.txt"), "orphan");
    writeFileSync(join(orphan, "input-2.sse"), "raw SSE");
    writeFileSync(join(orphan, "input.response.json"), "unary");
    writeFileSync(join(orphan, "expected.jsonl"), "ignored");

    assert.deepEqual(listProviderInputFiles(root), [
      join(mapped, "input.chunks.txt"),
      join(orphan, "input-1.chunks.txt"),
      join(orphan, "input-2.sse"),
      join(orphan, "input.response.json"),
    ]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("audits recorded inbound evidence without direct-provider golden names", async t => {
  const version = "7.65.0";
  const path = "testdata/inbound/openai-compatible/recorded/chat-text";
  for (const [name, mutate, expectation] of [
    ["valid fresh case", (_dir: string) => {}, null],
    ["missing config", (dir: string) => rmSync(join(dir, "config.yaml")), /config\.yaml/],
    ["missing expectation", (dir: string) => rmSync(join(dir, "expected-inbound-chat.json")), /expected-inbound-chat\.json/],
    ["mismatched expectation", (dir: string) => {
      const file = join(dir, "expected-inbound-chat.json");
      const expected = JSON.parse(readFileSync(file, "utf8"));
      expected.capture.completed = false;
      writeFileSync(file, JSON.stringify(expected));
    }, /differs from the acquired SDK result/],
  ] as const) await t.test(name, async t => {
    const root = mkdtempSync(join(tmpdir(), "inbound-inventory-"));
    t.after(() => rmSync(root, { force: true, recursive: true }));
    const dir = join(root, path);
    cpSync(join(import.meta.dirname, "..", path), dir, { recursive: true });
    mutate(dir);
    const result = await checkFixtureEvidence(root, version);
    assert.equal(result.inboundCount, 1);
    assert.equal(result.providerCounts.size, 0);
    if (expectation) assert.match(result.errors.join("\n"), expectation);
    else assert.deepEqual(result.errors, []);
  });

  const root = mkdtempSync(join(tmpdir(), "unknown-inbound-inventory-"));
  t.after(() => rmSync(root, { force: true, recursive: true }));
  const legitimate = join(root, path);
  cpSync(join(import.meta.dirname, "..", path), legitimate, { recursive: true });
  const dir = join(root, "testdata/inbound/unknown/recorded/partial");
  mkdirSync(dir, { recursive: true });
  cpSync(join(legitimate, "recording.json"), join(dir, "recording.json"));
  assert.match((await checkFixtureEvidence(root, version)).errors.join("\n"), /no recognized inbound acquisition profile/);
  rmSync(join(root, "testdata/inbound/unknown"), { recursive: true });
  const recorded = dirname(legitimate);
  const displaced = join(root, "displaced");
  renameSync(recorded, displaced);
  symlinkSync(displaced, recorded, "dir");
  const rejected = await checkFixtureEvidence(root, version);
  assert.equal(rejected.inboundCount, 0);
  assert.match(rejected.errors.join("\n"), /recorded is a symlink in the inbound acquisition path/);
});

test("audit treats config-only Messages as a missing acquisition, not an unknown profile or a passing row", async t => {
  const root = mkdtempSync(join(tmpdir(), "inbound-messages-audit-"));
  t.after(() => rmSync(root, { force: true, recursive: true }));
  const chat = "testdata/inbound/openai-compatible/recorded/chat-text";
  cpSync(join(import.meta.dirname, "..", chat), join(root, chat), { recursive: true });
  const path = join(root, "testdata/inbound/anthropic/recorded/messages-pending");
  mkdirSync(path, { recursive: true });
  writeFileSync(join(path, "config.yaml"), 'model: claude-haiku-4-5-20251001\nprompt: "Say hello in a short sentence."\n');
  const result = await checkFixtureEvidence(root, "7.65.0", "1.14.0");
  assert.equal(result.inboundCount, 1);
  assert.equal(result.messagesInboundCount, 1);
  assert.match(result.errors.join("\n"), /messages-pending:.*no replay inputs found/);
  assert.doesNotMatch(result.errors.join("\n"), /no recognized inbound acquisition profile/);
});

test("audits the genuine Messages acquisition independently of Chat", async t => {
  const chat = "testdata/inbound/openai-compatible/recorded/chat-text";
  const messages = "testdata/inbound/anthropic/recorded/messages-text";
  for (const [name, mutate, error] of [
    ["unchanged acquisition", (_dir: string) => {}, null],
    ["missing Messages expectation", (dir: string) => rmSync(join(dir, messagesExpectedFile)), /expected-inbound-messages\.json/],
    ["stale Messages expectation", (dir: string) => {
      const file = join(dir, messagesExpectedFile);
      const expectation = JSON.parse(readFileSync(file, "utf8"));
      expectation.inputs["config.yaml"] = "stale";
      writeFileSync(file, JSON.stringify(expectation));
    }, /stale Messages acquisition digests/],
    ["changed native input", (dir: string) => appendFileSync(join(dir, "input.chunks.txt"), "\n"), /live acquisition inputs did not match/],
  ] as const) await t.test(name, async t => {
    const root = mkdtempSync(join(tmpdir(), "messages-evidence-audit-"));
    t.after(() => rmSync(root, { force: true, recursive: true }));
    for (const file of [chat, messages]) cpSync(join(import.meta.dirname, "..", file), join(root, file), { recursive: true });
    mutate(join(root, messages));
    const result = await checkFixtureEvidence(root, "7.65.0", "1.14.0");
    assert.equal(result.inboundCount, 1);
    assert.equal(result.messagesInboundCount, 1);
    if (error) {
      assert.equal(result.errors.length, 1);
      assert.match(result.errors[0], error);
    } else assert.deepEqual(result.errors, []);
  });
});

test("audits agent acquisition independently and refuses missing or extra evidence", async t => {
  const root = mkdtempSync(join(tmpdir(), "agent-evidence-audit-"));
  t.after(() => rmSync(root, { force: true, recursive: true }));
  const chat = "testdata/inbound/openai-compatible/recorded/chat-text";
  const agent = "testdata/inbound/agents/pi-openai";
  for (const path of [chat, agent]) cpSync(join(import.meta.dirname, "..", path), join(root, path), { recursive: true });
  const audit = () => checkFixtureEvidence(root, "7.65.0");
  const intact = await audit();
  assert.equal(intact.agentInboundCount, 1);
  assert.deepEqual(intact.errors, []);
  const extra = join(root, agent, "input-3.sse");
  cpSync(join(root, agent, "input-2.sse"), extra);
  assert.match((await audit()).errors.join("\n"), /unreferenced evidence/);
  rmSync(extra);
  const replay = join(root, agent, "replay.json");
  renameSync(replay, join(root, "enrollment.json"));
  symlinkSync(join(root, "enrollment.json"), replay);
  assert.match((await audit()).errors.join("\n"), /invalid agent capture file: replay\.json/);
  rmSync(replay);
  assert.match((await audit()).errors.join("\n"), /ENOENT.*replay\.json/);
  rmSync(join(root, agent), { recursive: true });
  const refusal = "testdata/inbound/agents/codex-openai";
  cpSync(join(import.meta.dirname, "..", refusal), join(root, refusal), { recursive: true });
  const refusalFile = join(root, refusal, "replay.json");
  const enrollment = JSON.parse(readFileSync(refusalFile, "utf8"));
  delete enrollment[0].expectedFailure.control;
  writeFileSync(refusalFile, JSON.stringify(enrollment));
  assert.match((await audit()).errors.join("\n"), /pre-native refusal enrollment requires an admission control/);
});

test("Messages expectation readers fail closed on missing, stale or linked evidence", t => {
  const dir = mkdtempSync(join(tmpdir(), "messages-expectation-audit-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const version = "1.14.0";
  const read = () => readMessagesExpectation(dir, version, { "config.yaml": "current" });
  const file = join(dir, messagesExpectedFile);
  assert.throws(read, /ENOENT/);
  writeFileSync(file, JSON.stringify({ reference: { client: "anthropic-node", version }, inputs: { "config.yaml": "stale" } }));
  assert.throws(read, /stale Messages acquisition digests/);
  writeFileSync(file, JSON.stringify({ reference: { client: "anthropic-node", version: "0.0.0" }, inputs: { "config.yaml": "current" } }));
  assert.throws(read, /stale Messages SDK pin/);
  renameSync(file, join(dir, "displaced.json"));
  symlinkSync("displaced.json", file);
  assert.throws(read, /not a regular Messages expectation file/);
});

test("CI can list pinned fixture refspecs with Node's native TypeScript stripping", () => {
  const result = execFileSync(process.execPath, ["--input-type=module", "-e", `
    import { providerFixtureReleases } from "./coverage-inventory.mts";
    for (const { ref } of providerFixtureReleases("..")) console.log(\`\${ref}:\${ref}\`);
  `], { cwd: import.meta.dirname, env: { ...process.env, NODE_OPTIONS: undefined }, encoding: "utf8" });
  assert.deepEqual(result.trimEnd().split("\n").map(line => line.match(/^refs\/tags\/@ai-sdk\/([^@]+)@[^:]+:refs\/tags\/@ai-sdk\//)?.[1]),
    ["anthropic", "amazon-bedrock", "openai", "openai-compatible"]);
});

test("checks the inventory and bytes at each registered provider release", async t => {
  const root = mkdtempSync(join(tmpdir(), "coverage-inventory-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const upstream = join(root, "upstream");
  const conformance = join(root, "conformance");
  mkdirSync(upstream);
  const git = (...args: string[]) => execFileSync("git", [
    "-C", upstream,
    "-c", "user.name=Fixture Test", "-c", "user.email=fixture@example.test",
    "-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false",
    "-c", "core.hooksPath=/dev/null", "-c", "core.autocrlf=false",
    ...args,
  ], { encoding: "utf8" }).trim();
  const put = (root: string, path: string, value: string) => {
    const destination = join(root, path);
    mkdirSync(dirname(destination), { recursive: true });
    writeFileSync(destination, value);
  };
  const commit = (message: string) => {
    git("add", ".");
    git("commit", "--quiet", "-m", message);
    return git("rev-parse", "HEAD");
  };

  const packages = {
    "@ai-sdk/anthropic": "4.0.1",
    "@ai-sdk/amazon-bedrock": "5.0.1",
    "@ai-sdk/openai": "4.0.2",
    "@ai-sdk/openai-compatible": "3.0.1",
  };
  const compatibleTag = "@ai-sdk/openai-compatible@3.0.1";
  const compatibleFixtures = "packages/openai-compatible/src/chat/__fixtures__";
  const compatibleIndex = "openai-compatible/upstream/INDEX.yaml";
  const importedInput = "openai-compatible/upstream/sample/input.response.json";
  const exactBytes = '"release bytes"\n';
  const sharedBytes = '"shared revision bytes"\n';

  git("init", "--quiet");
  for (const [name, version] of Object.entries(packages)) {
    put(upstream, `packages/${name.split("/")[1]}/package.json`, JSON.stringify({ name, version }));
  }
  put(upstream, `${compatibleFixtures}/sample.json`, exactBytes);
  put(upstream, `${compatibleFixtures}/release-only.json`, "null\n");
  const compatibleCommit = commit("compatible release");
  git("tag", "-a", compatibleTag, "-m", "compatible release");

  put(upstream, `${compatibleFixtures}/sample.json`, sharedBytes);
  git("rm", "--quiet", `${compatibleFixtures}/release-only.json`);
  put(upstream, `${compatibleFixtures}/shared-only.json`, "null\n");
  put(upstream, "packages/openai/src/responses/__fixtures__/openai-only.json", "null\n");
  const sharedCommit = commit("shared revision and other provider releases");
  for (const [name, version] of Object.entries(packages)) {
    const tag = `${name}@${version}`;
    if (tag !== compatibleTag) git("tag", tag);
  }
  put(conformance, "upstream.yaml", JSON.stringify({ upstream: { commit: sharedCommit }, packages }));
  put(conformance, "openai/upstream/INDEX.yaml", "openai-only: null\n");
  put(conformance, "openai-compatible/upstream/sample/config.yaml", "operation: generate\n");
  put(conformance, compatibleIndex, "sample: sample\nrelease-only: null\n");
  put(conformance, importedInput, exactBytes);

  await t.test("accepts imports and indexes matching independent releases, not the shared commit", () => {
    assert.deepEqual(checkProviderInventories(conformance, upstream), []);
  });

  await t.test("checks the tagged tree even when the checkout has a local replacement", () => {
    git("replace", compatibleCommit, sharedCommit);
    try {
      assert.deepEqual(checkProviderInventories(conformance, upstream), []);
    } finally {
      git("replace", "-d", compatibleCommit);
    }
  });

  await t.test("rejects bytes and index entries that only match the shared commit", () => {
    put(conformance, compatibleIndex, "sample: sample\nshared-only: null\n");
    put(conformance, importedInput, sharedBytes);
    assert.deepEqual(checkProviderInventories(conformance, upstream), [
      "openai-compatible/upstream INDEX is missing pinned fixture release-only",
      "openai-compatible/upstream sample is not byte-identical to " +
        `${compatibleFixtures}/sample.json at ${compatibleCommit}`,
      "openai-compatible/upstream INDEX references nonexistent pinned fixture shared-only",
    ]);
  });

  await t.test("requires the exact tag even when the shared commit has a matching manifest", () => {
    git("tag", "-d", compatibleTag);
    assert.throws(() => checkProviderInventories(conformance, upstream), /missing.*@ai-sdk\/openai-compatible@3\.0\.1/);
  });

  await t.test("rejects a tag whose package manifest has a different name or version", () => {
    for (const manifest of [
      { name: "@ai-sdk/openai-compatible", version: "3.0.0" },
      { name: "@ai-sdk/other", version: "3.0.1" },
    ]) {
      put(upstream, "packages/openai-compatible/package.json", JSON.stringify(manifest));
      const wrongCommit = commit("mismatched package manifest");
      git("tag", "-f", compatibleTag, wrongCommit);
      assert.throws(() => checkProviderInventories(conformance, upstream), /expected @ai-sdk\/openai-compatible@3\.0\.1/);
    }
  });
});
