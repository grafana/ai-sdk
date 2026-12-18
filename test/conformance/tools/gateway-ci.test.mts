import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";

const repository = resolve(import.meta.dirname, "../../..");

test("the Vertex replay command must fail without the required test witness", () => {
  const tasks = readFileSync(resolve(repository, "mise.toml"), "utf8");
  const task = tasks.split("[tasks.test-conformance-gateway-vertex]")[1]?.split(/\n\[/)[0];
  assert.match(task ?? "", /GATEWAY_REQUIRE_VERTEX_WITNESS=1/);
});

for (const timeout of [true, false]) test(timeout ? "a canceled replay build does not discard command builds"
  : "a failed ProviderWire build does not discard the independent Vertex build", () => {
  const scratch = mkdtempSync(join(tmpdir(), "gateway-ci-timeout-"));
  const marker = join(scratch, "stuck-go");
  try {
    writeFileSync(join(scratch, "go"), `#!/usr/bin/env node
const fs = require('node:fs');
const args = process.argv.slice(2);
if (args[0] === 'list') {
  const root = ${JSON.stringify(repository)};
  console.log(JSON.stringify({ Dir: args.at(-1).endsWith('/grafana') ? root + '/providers/grafana' : root }));
} else if (${timeout} && args.includes('-race')) {
  const marker = ${JSON.stringify(marker)};
  fs.writeFileSync(marker + '.tmp', String(process.pid));
  fs.renameSync(marker + '.tmp', marker);
  setInterval(() => {}, 60_000);
} else if (${!timeout} && args.includes('./cmd/gateway-client')) {
  process.exit(23);
} else {
  fs.writeFileSync(args[args.indexOf('-o') + 1], 'fake executable');
}
`, { mode: 0o700 });
    const output = join(scratch, "bundle");
    const build = `
import { buildGatewayCI } from './gateway-ci-build.mts';
import { existsSync } from 'node:fs';
const replay = new AbortController();
const other = new AbortController();
const waitForSpawn = setInterval(() => {
  if (existsSync(${JSON.stringify(marker)})) {
    clearInterval(waitForSpawn);
    replay.abort();
  }
}, 10);
try {
  await buildGatewayCI(${JSON.stringify(output)}, other.signal, name => name === 'replay' ? replay.signal : other.signal);
} finally {
  clearInterval(waitForSpawn);
}
`;
    const result = spawnSync(process.execPath, ["--import", "tsx", "--input-type=module", "-e", build], {
      cwd: import.meta.dirname, env: { ...process.env, PATH: `${scratch}:${process.env.PATH}` }, timeout: 90_000, encoding: "utf8",
    });
    assert.ifError(result.error);
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stderr, timeout ? /replay build failed:.*command canceled/ : /ProviderWire client build failed:.*exited 23/);
    const receipt = JSON.parse(readFileSync(join(output, "binaries/build.json"), "utf8"));
    assert.equal(receipt.replayReady, !timeout);
    assert.equal(receipt.commandReady, true);
    assert.equal(receipt.clientReady, timeout);
    if (timeout) {
      const stuck = Number(readFileSync(marker, "utf8"));
      assert.ok(stuck > 0);
      assert.throws(() => process.kill(stuck, 0), { code: "ESRCH" });
    }
  } finally {
    try {
      if (existsSync(marker)) {
        const pid = Number(readFileSync(marker, "utf8"));
        if (Number.isSafeInteger(pid) && pid > 0) {
          try { process.kill(pid, "SIGKILL"); }
          catch (error) { if ((error as NodeJS.ErrnoException).code !== "ESRCH") throw error; }
        }
      }
    } finally {
      rmSync(scratch, { recursive: true, force: true });
    }
  }
});
