import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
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

for (const [label, profile, scenario, blocked] of [
  ["Chat", "openai-chat", "openai-compatible/recorded/chat-text", "@anthropic-ai/sdk"],
  ["Messages", "anthropic-messages", "anthropic/recorded/messages-text", "openai"],
] as const) {
  test(`${label} exact offline generation does not load the sibling official SDK`, () => {
    const result = runWithoutSiblingSDK("generate.mts", blocked, { CONFORMANCE_PROFILE: profile }, ["--check", "--scenario", scenario]);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(result.stdout, `verified: ${scenario}\n`);
  });
}
