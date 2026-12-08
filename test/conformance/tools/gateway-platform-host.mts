import { spawn } from "node:child_process";
import { join } from "node:path";

interface Ready {
  url: string;
  routePrefix: string;
}

export async function startPlatformHost({
  binaries, gateway, catalog, token, key, signal, topology = "self-hosted", plugin = "gateway", proxy, abortObserver,
}: {
  binaries: string;
  gateway: string;
  catalog: string;
  token: string;
  key: string;
  signal: AbortSignal;
  topology?: "self-hosted" | "cloud";
  plugin?: "gateway" | "gateway-catalog";
  proxy?: { url: string; ca: string; secret: string };
  abortObserver?: string;
}) {
  signal.throwIfAborted();
  const processEnv = {
    PATH: process.env.PATH,
    HOME: binaries,
    TMPDIR: process.env.TMPDIR,
    GF_PLUGIN_ACCESS_MODE: topology,
    GF_PLUGIN_MODEL_CATALOG: catalog,
    GATEWAY_CONFORMANCE_BACKEND_KEY: key,
    GORACE: "halt_on_error=1",
    ...(topology === "cloud" ? { GF_PLUGIN_ACCESS_INTERNAL_SERVICES: "integration" } : {}),
    ...(proxy ? { HTTPS_PROXY: proxy.url, NO_PROXY: "localhost,127.0.0.1", GATEWAY_TEST_CA_FILE: proxy.ca,
      GODEBUG: "x509usefallbackroots=1" } : {}),
  };
  const child = spawn(join(binaries, "plugin-host"), [
    "--plugin", join(binaries, plugin),
    "--topology", topology,
    "--service-account-token", token,
    "--route-deadline", "10s",
    "--manifest", join(gateway, "src/app-sdk-manifest.json"),
    ...(abortObserver ? ["--chat-abort-observer", abortObserver] : []),
  ], { detached: true, cwd: gateway, env: processEnv, stdio: ["ignore", "pipe", "pipe"] });
  let logs = "";
  let spawnError: Error | undefined;
  let credentialLeaked = false;
  let raceDetected = false;
  child.stderr.setEncoding("utf8").on("data", (data: string) => {
    const current = logs + data;
    credentialLeaked ||= [key, proxy?.secret].some(secret => !!secret && current.includes(secret));
    raceDetected ||= current.includes("WARNING: DATA RACE");
    logs = current.slice(-64 * 1024);
  });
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
      if (raceDetected) throw new Error("platform host or plugin emitted a race report");
      if (credentialLeaked) throw new Error("native credential present in raw platform host stderr");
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
    return { url: ready.url + ready.routePrefix + "/v1/", origin: ready.url, close, logs: () => logs };
  } catch (error) {
    const cleanup = await close().catch(String);
    throw new Error(`${error}\n${cleanup ?? logs}`);
  }
}
