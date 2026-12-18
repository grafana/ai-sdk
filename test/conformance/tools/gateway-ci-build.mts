import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { buildGoClientCapture } from "../../../ai-gateway/test/providerwire-v4/go-client-capture.ts";
import { buildInboundGoDriver } from "./gateway-inbound.mts";
import { command } from "./gateway-runtime.mts";

const root = dirname(import.meta.dirname);
const gateway = resolve(root, "../../ai-gateway");
const buildTimeout = 300_000;

async function measure(work: () => Promise<unknown>) {
  const start = performance.now();
  await work();
  return performance.now() - start;
}

async function build(output: string, signal: AbortSignal) {
  mkdirSync(output);
  const binaries = join(output, "binaries");
  mkdirSync(binaries);
  const timings: Record<string, { pluginHostBuildMs: number; goDriverBuildMs: number }> = {};
  const go = (cwd: string, directory: string, name: string, pkg: string, ...flags: string[]) =>
    command("go", ["build", "-mod=readonly", ...flags, "-o", join(directory, name), pkg], { cwd, signal, timeout: buildTimeout });

  async function inbound() {
    const hostBuildMs = await measure(() => go(gateway, binaries, "race-plugin-host", "./test/platformhost/cmd/plugin-host", "-race"));
    for (const flavor of ["legacy", "responses"] as const) {
      const directory = join(binaries, flavor);
      const responses = flavor === "responses";
      mkdirSync(directory);
      const pluginBuildMs = await measure(() => go(gateway, directory, "gateway", "./pkg", "-race", ...(responses ? ["-tags=gatewaytest"] : [])));
      const goDriverBuildMs = await measure(() => buildInboundGoDriver(gateway, join(directory, "sdk-driver"), signal, responses));
      timings[flavor] = { pluginHostBuildMs: hostBuildMs + pluginBuildMs, goDriverBuildMs };
    }
  }

  async function commandSuite() {
    const directory = join(binaries, "command");
    mkdirSync(directory);
    await go(gateway, directory, "grafana-ai-gateway", "./pkg");
    await go(gateway, directory, "grafana-ai-gateway-native-proxy", "./pkg", "-tags=gatewaytest");
    await go(gateway, directory, "plugin-host", "./test/platformhost/cmd/plugin-host");
    buildGoClientCapture(directory);
  }

  const replay = async () => {
    await go(root, binaries, "gateway-client", "./cmd/gateway-client", "-tags=conformance");
    await inbound();
  };
  async function prepare(name: string, work: () => Promise<void>) {
    try {
      await work();
      return true;
    } catch (error) {
      console.error(`${name} build failed: ${String(error)}`);
      return false;
    }
  }
  const [replayReady, commandReady] = await Promise.all([prepare("replay", replay), prepare("command tests", commandSuite)]);
  signal.throwIfAborted();
  writeFileSync(join(binaries, "build.json"), JSON.stringify({ replayReady, commandReady, timings }, null, 2) + "\n", { flag: "wx" });
}

if (import.meta.main) {
  const output = process.argv[2];
  assert.ok(process.argv.length === 3 && output, "provide a new Gateway CI bundle staging directory");
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const) process.on(signal, () => controller.abort(new Error(signal)));
  build(resolve(output), controller.signal).catch(error => { console.error(error); process.exitCode = 1; });
}
