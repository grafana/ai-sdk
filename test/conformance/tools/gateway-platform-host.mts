import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { join } from "node:path";
import { Agent, fetch } from "undici";

interface Ready {
  url: string;
  routePrefix: string;
}

export async function startPlatformHost({
  binaries, gateway, catalog, token, key, signal, customEndpoint,
}: {
  binaries: string;
  gateway: string;
  catalog: string;
  token: string;
  key: string;
  signal: AbortSignal;
  customEndpoint?: string;
}) {
  signal.throwIfAborted();
  const processEnv = {
    PATH: process.env.PATH,
    HOME: binaries,
    TMPDIR: process.env.TMPDIR,
    GF_PLUGIN_ACCESS_MODE: "self-hosted",
    GF_PLUGIN_MODEL_CATALOG: catalog,
    GATEWAY_CONFORMANCE_BACKEND_KEY: key,
    ...(customEndpoint && { GF_PLUGIN_CUSTOM_ENDPOINTS: customEndpoint }),
    GORACE: "halt_on_error=1 atexit_sleep_ms=0",
  };
  const child = spawn(join(binaries, "plugin-host"), [
    "--plugin", join(binaries, "gateway"),
    "--topology", "self-hosted",
    "--service-account-token", token,
    "--route-deadline", "10s",
    "--manifest", join(gateway, "src/app-sdk-manifest.json"),
  ], { detached: true, cwd: gateway, env: processEnv, stdio: ["ignore", "pipe", "pipe"] });
  let logs = "";
  let spawnError: Error | undefined;
  child.stderr.setEncoding("utf8").on("data", (data: string) => { logs = (logs + data).slice(-64 * 1024); });
  child.on("error", error => { spawnError = error; });
  const exited = new Promise<number | null>(resolve => child.once("close", resolve));

  function killGroup() {
    if (!child.pid) return;
    try { process.kill(-child.pid, "SIGKILL"); }
    catch (error) {
      if (!(error instanceof Error) || !("code" in error) || error.code !== "ESRCH") throw error;
    }
  }

  async function close() {
    const timer = setTimeout(() => {
      try { killGroup(); }
      catch (error) { spawnError = error instanceof Error ? error : new Error(String(error)); }
    }, 10_000);
    try {
      if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
      const code = await exited;
      killGroup();
      if (spawnError) throw spawnError;
      if (code !== 0) throw new Error(`platform host exited ${code ?? child.signalCode}\n${logs}`);
      if (logs.includes("WARNING: DATA RACE")) throw new Error(logs);
    } finally {
      clearTimeout(timer);
    }
  }

  try {
    let dispose = () => {};
    const ready = await new Promise<Ready>((resolve, reject) => {
      const timeout = setTimeout(() => reject(new Error("platform host startup timed out")), 30_000);
      const cancel = () => reject(new Error("platform host startup canceled"));
      const onExit = () => reject(new Error("platform host exited before readiness"));
      let buffer = "";
      const onData = (data: string) => {
        buffer += data;
        if (buffer.length > 4096) reject(new Error("platform host readiness exceeded limit"));
        else if (buffer.includes("\n")) {
          try {
            const value = JSON.parse(buffer.split("\n", 1)[0]) as Ready;
            const url = new URL(value.url);
            if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || url.origin !== value.url ||
                !/^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+$/.test(value.routePrefix)) {
              throw new Error("platform host returned an unexpected readiness endpoint");
            }
            resolve(value);
          } catch (error) { reject(error); }
        }
      };
      child.stdout.setEncoding("utf8").on("data", onData);
      child.once("close", onExit);
      signal.addEventListener("abort", cancel, { once: true });
      dispose = () => {
        clearTimeout(timeout);
        signal.removeEventListener("abort", cancel);
        child.removeListener("close", onExit);
        child.stdout.removeListener("data", onData);
        child.stdout.resume();
      };
    }).finally(() => dispose());
    const namespaceURL = ready.url + ready.routePrefix;
    return { namespaceURL, close, logs: () => logs };
  } catch (error) {
    const cleanup = await close().catch(String);
    throw new Error(`${error}\n${cleanup ?? logs}`);
  }
}

export async function saveCustomerCatalog(namespaceURL: string, token: string, key: string, spec: object, signal: AbortSignal) {
  const endpoint = new URL(namespaceURL);
  assert.ok(endpoint.protocol === "http:" && endpoint.hostname === "127.0.0.1" && endpoint.port &&
    !endpoint.username && !endpoint.password && !endpoint.search && !endpoint.hash, "customer catalog requires a loopback endpoint");
  const name = "customer-conformance";
  const dispatcher = new Agent();
  try {
    const response = await fetch(`${namespaceURL}/modelcatalogs`, {
      method: "POST", redirect: "error", dispatcher, signal: AbortSignal.any([signal, AbortSignal.timeout(5_000)]),
      headers: { authorization: `Bearer ${token}`, "content-type": "application/json" },
      body: JSON.stringify({ apiVersion: "aigateway.ext.grafana.app/v1alpha1", kind: "ModelCatalog", metadata: { name },
        spec, secure: { replay: { create: key } } }),
    });
    await response.arrayBuffer();
    assert.equal(response.status, 201, "could not save the customer-key catalog");
    return `${namespaceURL}/modelcatalogs/${name}`;
  } finally {
    await dispatcher.destroy();
  }
}
