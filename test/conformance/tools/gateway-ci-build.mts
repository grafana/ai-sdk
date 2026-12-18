import assert from "node:assert/strict";
import { mkdirSync, realpathSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { command } from "./gateway-command.mts";

const root = dirname(import.meta.dirname);
const repository = resolve(root, "../..");
const gateway = join(repository, "ai-gateway");
const goClient = join(repository, "providers/grafana");
const buildTimeout = 300_000;
const helperTimeout = 12 * 60_000;

async function measure(work: () => Promise<unknown>) {
  const start = performance.now();
  await work();
  return performance.now() - start;
}

export async function buildGatewayCI(output: string, signal: AbortSignal, deadline = (_name: string) => AbortSignal.timeout(helperTimeout)) {
  mkdirSync(output);
  const binaries = join(output, "binaries");
  mkdirSync(binaries);
  const timings: Record<string, { pluginHostBuildMs: number; goDriverBuildMs: number }> = {};
  async function go(signal: AbortSignal, cwd: string, directory: string, name: string, pkg: string, ...flags: string[]) {
    const elapsed = await measure(() => command("go", ["build", "-mod=readonly", ...flags, "-o", join(directory, name), pkg], {
      cwd, signal, timeout: buildTimeout,
    }));
    console.log(`Built ${name} ${flags.join(" ")} in ${Math.round(elapsed / 1000)}s`);
  }

  async function inbound(scope: AbortSignal) {
    const { buildInboundGoDriver } = await import("./gateway-inbound.mts");
    scope.throwIfAborted();
    const hostBuildMs = await measure(() => go(scope, gateway, binaries, "race-plugin-host", "./test/platformhost/cmd/plugin-host", "-race"));
    for (const flavor of ["legacy", "responses"] as const) {
      const directory = join(binaries, flavor);
      const responses = flavor === "responses";
      mkdirSync(directory);
      const pluginBuildMs = await measure(() => go(scope, gateway, directory, "gateway", "./pkg", "-race", ...(responses ? ["-tags=gatewaytest"] : [])));
      const goDriverBuildMs = await measure(() => buildInboundGoDriver(gateway, join(directory, "sdk-driver"), scope, responses));
      timings[flavor] = { pluginHostBuildMs: hostBuildMs + pluginBuildMs, goDriverBuildMs };
    }
  }

  async function commandSuite(scope: AbortSignal) {
    const directory = join(binaries, "command");
    mkdirSync(directory);
    await go(scope, gateway, directory, "grafana-ai-gateway", "./pkg");
    await go(scope, gateway, directory, "grafana-ai-gateway-native-proxy", "./pkg", "-tags=gatewaytest");
    await go(scope, gateway, directory, "plugin-host", "./test/platformhost/cmd/plugin-host");
    for (const [module, expected] of [["github.com/grafana/ai-sdk", repository], ["github.com/grafana/ai-sdk/providers/grafana", goClient]]) {
      const info = await command("go", ["list", "-mod=readonly", "-m", "-json", module], { cwd: goClient, signal: scope });
      assert.equal(realpathSync(JSON.parse(info).Dir), realpathSync(expected), `${module} must resolve to candidate source`);
    }
    await go(scope, goClient, directory, "go-client-capture", "./internal/capture");
  }

  async function prepare(name: string, work: (scope: AbortSignal) => Promise<void>) {
    const scope = AbortSignal.any([signal, deadline(name)]);
    try {
      await work(scope);
      scope.throwIfAborted();
      return true;
    } catch (error) {
      console.error(`${name} build failed: ${String(error)}`);
      return false;
    }
  }
  const [replayReady, commandReady, clientReady] = await Promise.all([
    prepare("replay", inbound), prepare("command tests", commandSuite), prepare("ProviderWire client", async scope => {
      await go(scope, root, binaries, "gateway-client", "./cmd/gateway-client", "-tags=conformance");
    }),
  ]);
  signal.throwIfAborted();
  writeFileSync(join(binaries, "build.json"), JSON.stringify({ replayReady, commandReady, clientReady, timings }, null, 2) + "\n", { flag: "wx" });
}

if (import.meta.main) {
  const output = process.argv[2];
  assert.ok(process.argv.length === 3 && output, "provide a new Gateway CI bundle staging directory");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.on(signal, () => controller.abort(new Error(signal)));
  buildGatewayCI(resolve(output), controller.signal).catch(error => { console.error(error); process.exitCode = 1; });
}
