import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { command } from "./gateway-command.mts";
import { pinnedModule } from "./gateway-conformance.mts";
import { runResponsesTerminals, terminalRows } from "./gateway-responses-terminal-cases.mts";
import { responsesGoModule } from "./gateway-responses-inbound.mts";
import { prepareResponsesReplayTLS } from "./gateway-responses-tls.mts";
import { officialClientPin } from "./official-profile.mts";

const tools = import.meta.dirname;
const gateway = resolve(tools, "../../../ai-gateway");

test("mounted Responses failure and termination with pinned OpenAI clients", async t => {
  const binaries = mkdtempSync(join(tmpdir(), "responses-terminal-mounted-"));
  t.after(() => rmSync(binaries, { recursive: true, force: true }));
  const driverFile = join(binaries, "sdk-driver");
  const pins = {
    "openai-go": pinnedModule(readFileSync(join(gateway, "go.mod"), "utf8"), responsesGoModule),
    "openai-node": officialClientPin("openai"),
  };
  verifyChatReferenceVersion(pins["openai-node"]);
  const signal = t.signal;
  const tls = await prepareResponsesReplayTLS(binaries, signal);
  await command("bash", ["scripts/build-command-contract.sh", binaries, "--replay-tls"], { cwd: gateway, signal, timeout: 300_000 });
  await command("go", ["build", "-mod=readonly", "-o", driverFile, "./test/conformance-driver"], { cwd: gateway, signal, timeout: 180_000 });
  const build = await command("go", ["version", "-m", driverFile], { signal });
  assert.ok(build.includes(`\tdep\t${responsesGoModule}\t${pins["openai-go"]}\t`), "built Go SDK pin differs");
  const secrets = new Set<string>([binaries]);
  const protect = (secret: string) => secrets.add(secret);
  const report = await runResponsesTerminals({ binaries, gateway, tools, driverFile, tls, signal, pins, protect });
  assert.deepEqual(report.rows.map(row => row.id), terminalRows.map(row => row.id));
  for (const row of report.rows) {
    await t.test(row.id, () => {
      const scrubbed = row.errors.map(message => {
        for (const secret of secrets) message = message.replaceAll(secret, "<test value>");
        return message;
      });
      assert.deepEqual(scrubbed, []);
      t.diagnostic(JSON.stringify({ id: row.id, source: row.source, sdkVersion: row.sdkVersion, exchanges: row.exchanges }));
    });
  }
  assert.deepEqual(report.errors, []);
  t.diagnostic(JSON.stringify({ publicPath: report.publicPath, upstreamInput: report.input }));
});
