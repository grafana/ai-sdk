import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { randomUUID } from "node:crypto";
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { createServer, type AddressInfo, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { build } from "esbuild";
import { command, commandEnvironment, maxLogBytes, type Run } from "./gateway-command.mts";
import { imageArgs, type Image } from "./gateway-image.mts";
import { grafanaHost, grafanaPort, removeContainer, replayHost } from "./gateway-runtime.mts";
import { nativeProxyCertificate, type BedrockReplayCredentials } from "./gateway-native-replay.mts";
import { nativeReplayAuthority } from "./gateway-lanes.mts";
import { openReplayControl, replayControlPort } from "./gateway-replay-control.mts";
import type { ReplayFinish, ReplayPorts } from "./gateway-replay-sidecar.mts";
import type { ReplayFixture, ReplaySession } from "./replay.mts";

export const replayImage = "node:24-alpine";
const entry = "gateway-replay.mjs";
const mount = "/replay";

export async function stageReplay(directory: string) {
  chmodSync(directory, 0o755);
  await build({
    entryPoints: [join(import.meta.dirname, "gateway-replay-sidecar.mts")], outfile: join(directory, entry),
    platform: "node", target: "node24", format: "esm", bundle: true, tsconfigRaw: {},
    banner: { js: 'import { createRequire } from "node:module"; const require = createRequire(import.meta.url);' },
  });
  const certificates = join(directory, "fixtures/native-proxy");
  mkdirSync(certificates, { recursive: true, mode: 0o755 });
  copyFileSync(nativeProxyCertificate, join(certificates, "cert.pem"));
  return join(directory, entry);
}

export async function listenForwarded(dial: () => ChildProcessWithoutNullStreams) {
  const connections = new Set<Promise<void>>();
  const sockets = new Set<Socket>();
  let lastError = "";
  const server = createServer({ allowHalfOpen: true }, socket => {
    sockets.add(socket);
    const child = dial();
    let stderr = Buffer.alloc(0);
    child.stderr.on("data", (chunk: Buffer) => { stderr = Buffer.concat([stderr, chunk]).subarray(-maxLogBytes); });
    const closed = new Promise<void>(resolve => child.once("close", () => resolve()));
    connections.add(closed);
    void closed.then(() => {
      connections.delete(closed);
      if (child.exitCode !== 0) {
        if (stderr.length) lastError = stderr.toString("utf8").trim();
        socket.destroy();
      }
    });
    child.on("error", error => { lastError = String(error); socket.destroy(); });
    child.stdin.on("error", () => socket.destroy());
    child.stdout.on("error", () => socket.destroy());
    socket.on("error", () => socket.destroy());
    socket.once("close", () => {
      sockets.delete(socket);
      child.kill("SIGKILL");
    });
    socket.pipe(child.stdin);
    child.stdout.pipe(socket);
  });
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => { server.removeListener("error", reject); resolve(); });
  });
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    lastError: () => lastError,
    async close() {
      for (const socket of sockets) socket.destroy();
      await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
      await Promise.all(connections);
    },
  };
}

export async function makeReplayTLS(directory: string, lanes: number, signal: AbortSignal, run: Run = command) {
  const names = ["api.openai.com", ...Array.from({ length: lanes }, (_, lane) => nativeReplayAuthority("bedrock", lane)!.split(":")[0])];
  const config = join(directory, "replay-tls.cnf");
  const certificate = join(directory, "replay-ca.pem");
  const keyFile = join(directory, "replay-key.pem");
  writeFileSync(config, `[req]\nprompt=no\ndistinguished_name=dn\nx509_extensions=ext\n[dn]\nCN=Gateway offline replay\n[ext]\nbasicConstraints=critical,CA:TRUE\nsubjectAltName=${names.map(name => `DNS:${name}`).join(",")}\n`);
  try {
    await run("openssl", ["req", "-config", config, "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-keyout", keyFile, "-out", certificate], { signal });
    return { certificate, tls: { cert: readFileSync(certificate, "utf8"), key: readFileSync(keyFile, "utf8") } };
  } finally { rmSync(keyFile, { force: true }); }
}

export async function startReplayStack(options: { image: Image; providers: string[]; lanes?: number; credentials: BedrockReplayCredentials; signal: AbortSignal; protect?: (value: string) => void; run?: Run }) {
  const run = options.run ?? command;
  const directory = realpathSync(mkdtempSync(join(tmpdir(), "gateway-conformance-replay-")));
  const staged = join(directory, "sidecar");
  const network = `conformance-${randomUUID()}`;
  const name = `${network}-replay`;
  const token = randomUUID();
  const forward = (target: string, port: number) => listenForwarded(() => spawn("docker", [
    "exec", "-i", name, "node", `${mount}/${entry}`, "tunnel", target, String(port),
  ], { env: commandEnvironment() }));
  let creatingNetwork = false;
  let creatingSidecar = false;
  let access: Awaited<ReturnType<typeof listenForwarded>> | undefined;
  let controlForward: Awaited<ReturnType<typeof listenForwarded>> | undefined;
  let control: ReturnType<typeof openReplayControl> | undefined;
  let ready = false;
  const close = async (): Promise<ReplayFinish> => {
    const errors: string[] = [];
    let stray: string[] = [];
    if (access) {
      try { await access.close(); }
      catch (error) { errors.push(`Grafana loopback cleanup: ${error}`); }
    }
    if (ready && control) {
      try {
        const result = await control.request<ReplayFinish>({ operation: "finish" });
        stray = result.stray;
        errors.push(...result.errors);
      } catch (error) { errors.push(`replay evidence and cleanup: ${error}`); }
    }
    try { await control?.close(); }
    catch (error) { errors.push(`replay control connection cleanup: ${error}`); }
    try { await controlForward?.close(); }
    catch (error) { errors.push(`replay control loopback cleanup: ${error}`); }
    if (creatingSidecar) {
      try { await removeContainer(name, run); }
      catch (error) { errors.push(`replay container cleanup: ${error}`); }
    }
    if (creatingNetwork) {
      try { await run("docker", ["network", "rm", network]); }
      catch (error) { if (!String(error).includes(`network ${network} not found`)) errors.push(`replay network cleanup: ${error}`); }
    }
    rmSync(directory, { recursive: true, force: true });
    return { stray, errors };
  };
  try {
    options.protect?.(token);
    mkdirSync(staged);
    await stageReplay(staged);
    writeFileSync(join(staged, "control-token"), token, { mode: 0o644 });
    const lanes = options.lanes ?? 1;
    const override = lanes > 1 && options.providers.includes("bedrock") ? await makeReplayTLS(directory, lanes, options.signal, run) : undefined;
    options.signal.throwIfAborted();
    creatingNetwork = true;
    await run("docker", ["network", "create", "--driver", "bridge", "--internal", "--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated", network], { signal: options.signal });
    creatingSidecar = true;
    await run("docker", ["run", "--detach", "--name", name, "--init", "--user", "node", ...imageArgs(options.image),
      "--network", network, "--network-alias", replayHost, "--volume", `${staged}:${mount}:ro,z`,
      ...["HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"].flatMap(key => ["--env", `${key}=`]),
      options.image.id, "node", `${mount}/${entry}`, "serve", "0.0.0.0", String(replayControlPort), `${mount}/control-token`], { signal: options.signal });
    controlForward = await forward("127.0.0.1", replayControlPort);
    const client = control = openReplayControl(controlForward.url, token, lanes);
    await client.ready(options.signal);
    const ports = await client.request<ReplayPorts>({ operation: "start", providers: options.providers, credentials: options.credentials, lanes, tls: override?.tls }, options.signal);
    ready = true;
    access = await forward(grafanaHost, grafanaPort);
    const native = ports.proxy ? {
      proxy: `http://${replayHost}:${ports.proxy}`,
      ca: override?.certificate ?? nativeProxyCertificate,
      env: options.providers.includes("bedrock") ? options.credentials : {},
    } : undefined;
    return {
      network, url: access.url, ports: ports.providers, native, close,
      activate: (provider: string, row: string, fixture: ReplayFixture) => client.request<null>({ operation: "activate", provider, row, fixture: { unary: fixture.unary, responses: fixture.responses.map(response => response.toString("base64")) } }, options.signal),
      deactivate: (provider: string) => client.request<ReplaySession>({ operation: "deactivate", provider }),
    };
  } catch (error) {
    const cleanup = await close();
    const forwardingError = controlForward?.lastError();
    if (forwardingError) cleanup.errors.unshift(`replay control tunnel: ${forwardingError}`);
    if (cleanup.errors.length) throw new Error(`replay stack startup: ${error}; ${cleanup.errors.join("; ")}`);
    throw error;
  }
}
