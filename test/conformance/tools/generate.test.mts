import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

const tools = import.meta.dirname;
const cli = join(tools, "generate.mts");
const unknownScenario = "__conformance_generator_unknown_case__";

function run(args: string[]) {
  const result = spawnSync(process.execPath, ["--import", "tsx", ...args], {
    cwd: tools, encoding: "utf8", timeout: 15_000,
  });
  assert.ifError(result.error);
  return result;
}

test("generator reports an unknown scenario through a symlink", () => {
  const directory = mkdtempSync(join(tmpdir(), "conformance-generator-"));
  try {
    const alias = join(directory, "generate.mts");
    symlinkSync(cli, alias);
    for (const entry of [cli, alias]) {
      const result = run([entry, "--scenario", unknownScenario]);
      assert.equal(result.status, 1, result.stderr);
      assert.match(result.stderr, /No test cases found/);
    }
  } finally { rmSync(directory, { recursive: true, force: true }); }
});

test("importing the direct model helper neither runs the CLI nor writes goldens", () => {
  const script = `
    import fs from "node:fs";
    import { syncBuiltinESMExports } from "node:module";
    process.argv = [process.execPath, ${JSON.stringify(cli)}, "--scenario", ${JSON.stringify(unknownScenario)}];
    fs.writeFileSync = fs.rmSync = () => { throw new Error("unexpected generator write"); };
    syncBuiltinESMExports();
    const { createModel } = await import(${JSON.stringify(join(tools, "direct-model.mts"))});
    if (typeof createModel !== "function") throw new Error("missing direct model helper");
  `;
  const result = run(["--input-type=module", "--eval", script]);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout, "");
  assert.equal(result.stderr, "");
});
