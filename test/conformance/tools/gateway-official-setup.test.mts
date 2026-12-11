import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readdirSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

function runWithoutSiblingSDK(script: string, blocked: string, env: NodeJS.ProcessEnv, args: string[]) {
  const preload = `
    import https from "node:https";
    import { registerHooks, syncBuiltinESMExports } from "node:module";
    https.request = () => {
      console.error("unexpected provider request");
      throw new Error("provider traffic is prohibited in this test");
    };
    syncBuiltinESMExports();
    registerHooks({ resolve(specifier, context, nextResolve) {
      if (specifier === ${JSON.stringify(blocked)} || specifier.startsWith(${JSON.stringify(blocked + "/")})) {
        throw new Error("unexpected sibling SDK import: " + specifier);
      }
      return nextResolve(specifier, context);
    } });
  `;
  const result = spawnSync(process.execPath, [
    "--preserve-symlinks-main", "--import", "tsx", "--import", `data:text/javascript,${encodeURIComponent(preload)}`, script, ...args,
  ], { cwd: import.meta.dirname, encoding: "utf8", env: { TMPDIR: process.env.TMPDIR, ...env }, timeout: 15_000 });
  assert.ifError(result.error);
  return result;
}

for (const [label, profile, scenario, blocked, credential, model, selector] of [
  ["Chat", "openai-chat", "openai-compatible/recorded/chat-text", "@anthropic-ai/sdk", "OPENAI_API_KEY", "gpt-4.1-mini", "openai-compatible/recorded/Chat Exact.Name"],
  ["Messages", "anthropic-messages", "anthropic/recorded/messages-text", "openai", "ANTHROPIC_API_KEY", "claude-haiku-4-5-20251001", "anthropic/recorded/messages-preflight"],
] as const) {
  test(`${label} recorder preflights a fresh case without the sibling official SDK`, t => {
    const root = mkdtempSync(join(tmpdir(), "inbound-recorder-"));
    t.after(() => rmSync(root, { recursive: true, force: true }));
    symlinkSync(import.meta.dirname, join(root, "tools"), "dir");
    const dir = join(root, "testdata", "inbound", selector);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "config.yaml"), `model: ${model}\nprompt: A public hello\n`);
    const entry = join(root, "tools", "record.mts");
    const args = ["--profile", profile, "--scenario", selector];
    const env = { [credential]: "offline-test-key" };
    const preflight = runWithoutSiblingSDK(entry, blocked, env, [...args, "--preflight"]);
    assert.equal(preflight.status, 0, preflight.stderr);
    assert.equal(preflight.stdout, `Official ${label} recording preflight passed: ${selector}; no request sent\n`);
    assert.equal(preflight.stderr, "");
    assert.deepEqual(readdirSync(dir), ["config.yaml"]);

    writeFileSync(join(dir, "extra"), "not a config-only directory");
    const rejected = runWithoutSiblingSDK(entry, blocked, env, args);
    assert.equal(rejected.status, 1, rejected.stderr);
    assert.match(rejected.stderr, new RegExp(`^official ${label} recording requires one (existing )?fresh config-only case directory\\n$`));
    assert.equal(rejected.stdout, "");
    assert.deepEqual(readdirSync(dir).sort(), ["config.yaml", "extra"]);
  });

  test(`${label} exact offline generation does not load the sibling official SDK`, () => {
    const result = runWithoutSiblingSDK("generate.mts", blocked, { CONFORMANCE_PROFILE: profile }, ["--check", "--scenario", scenario]);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(result.stdout, `verified: ${scenario}\n`);
  });
}
