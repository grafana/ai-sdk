import { chmodSync, cpSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { stringify } from "yaml";
import type { Config } from "./common.mts";
import { replayAdapter } from "./replay.mts";
import { command, maxLogBytes, type Run } from "./gateway-command.mts";
import { bedrockLaneRegion, nativeReplayAuthority, replayInstance } from "./gateway-lanes.mts";
import { imageArgs, imageReference, verifyRunningImage, type Image, type RunningImage } from "./gateway-image.mts";

export { command, type Run } from "./gateway-command.mts";

const startupTimeout = 180_000;
const catalogTimeout = 60_000;
const pollInterval = 500;
export const grafanaHost = "grafana";
export const grafanaPort = 3000;
const pluginSection = "plugin.grafana-aigateway-app";
export const pluginID = "grafana-aigateway-app";
export const routePrefix = "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default";
export const replayHost = "replay";
export const backendKey = "conformance-backend-key";
const providerKeySetting = "conformance_provider_key";
const providerKeyEnv = `GF_PLUGIN_${providerKeySetting.toUpperCase()}`;
const pluginMount = `/var/lib/grafana/plugins/${pluginID}`;
const settingsMount = "/etc/grafana/conformance.ini";
const catalogMount = "/etc/grafana/aigateway";
const provisioningMount = "/etc/grafana/provisioning";

export function buildModuleEvidence(output: string) {
  return output.split("\n").slice(1).flatMap(line => {
    if (line.startsWith("\t=>\t") && !/^v\d/.test(line.split("\t")[3] ?? "")) return ["\t=>\t<local replacement>\t(devel)"];
    return /^\t(?:(?:path|mod|dep|=>)\t|build\t(?:vcs\.|GOOS=|GOARCH=))/.test(line) ? [line] : [];
  }).join("\n");
}

export interface AllowedSkill {
  type: string;
  skillId: string;
  versions?: string[];
}

export interface CandidatePolicy {
  serverFallbacks?: { models?: string[]; allowDefault?: boolean };
  skills?: { allow: AllowedSkill[] };
}

export interface Route {
  rowID: string;
  instance: string;
  modelID: string;
  provider: string;
  model: string;
  replayURL: string;
  policy: CandidatePolicy;
  lane: number;
}

export function route(rowID: string, provider: string, config: Pick<Config, "model" | "providerOptions">, replayPort: number, lane = 0): Route {
  const instance = replayInstance(provider, lane);
  return {
    rowID, provider, model: config.model,
    instance, lane,
    modelID: `conformance/${instance}/${config.model}`,
    replayURL: provider === "openai"
      ? `https://${nativeReplayAuthority(provider, lane)}/v1`
      : `http://${replayHost}:${replayPort}${replayAdapter(provider).basePath}`,
    policy: candidatePolicy(provider, config.providerOptions),
  };
}

function candidatePolicy(provider: string, providerOptions: Config["providerOptions"]): CandidatePolicy {
  if (provider !== "anthropic") return {};
  const options = providerOptions?.anthropic as { fallbacks?: unknown; container?: { skills?: Array<{ type: string; skillId: string; version?: string }> } } | undefined;
  const policy: CandidatePolicy = {};
  if (options?.fallbacks === "default") policy.serverFallbacks = { allowDefault: true };
  else if (Array.isArray(options?.fallbacks)) policy.serverFallbacks = { models: options.fallbacks.map(fallback => (fallback as { model: string }).model) };
  const skills = options?.container?.skills;
  if (skills?.length) policy.skills = { allow: skills.map(skill => ({ type: skill.type, skillId: skill.skillId, ...(skill.version ? { versions: [skill.version] } : {}) })) };
  return policy;
}

function mergePolicies(policies: CandidatePolicy[]): CandidatePolicy {
  const models = new Set<string>();
  let allowDefault = false;
  const skills = new Map<string, AllowedSkill>();
  for (const policy of policies) {
    policy.serverFallbacks?.models?.forEach(model => models.add(model));
    allowDefault ||= policy.serverFallbacks?.allowDefault ?? false;
    for (const skill of policy.skills?.allow ?? []) {
      const key = `${skill.type}/${skill.skillId}`;
      const existing = skills.get(key);
      const versions = [...new Set([...existing?.versions ?? [], ...skill.versions ?? []])].sort();
      skills.set(key, { type: skill.type, skillId: skill.skillId, ...(versions.length ? { versions } : {}) });
    }
  }
  const merged: CandidatePolicy = {};
  if (models.size || allowDefault) merged.serverFallbacks = { ...(models.size ? { models: [...models].sort() } : {}), ...(allowDefault ? { allowDefault } : {}) };
  if (skills.size) merged.skills = { allow: [...skills.values()].sort((a, b) => `${a.type}/${a.skillId}`.localeCompare(`${b.type}/${b.skillId}`)) };
  return merged;
}

export function catalog(routes: Route[]): string {
  const providers: Record<string, Record<string, unknown>> = {};
  const models = new Map<string, Route[]>();
  for (const r of routes) {
    const backend = providers[r.instance];
    if (backend?.baseURL && backend.baseURL !== r.replayURL) throw new Error(`provider instance ${r.instance} has more than one replay URL`);
    providers[r.instance] = r.provider === "bedrock" ? { type: "bedrock", region: bedrockLaneRegion(r.lane) } : {
      type: r.provider, apiKeyEnv: providerKeyEnv,
      ...(r.provider === "openai" && !r.lane ? {} : { baseURL: r.replayURL }),
      ...(r.provider === "openai-compatible" ? { providerName: "openai-compatible", supportsStructuredOutputs: true } : {}),
    };
    models.set(r.modelID, [...models.get(r.modelID) ?? [], r]);
  }
  return stringify({
    providers,
    models: Object.fromEntries([...models].map(([modelID, [first, ...rest]]) => [modelID, {
      name: modelID,
      primary: { provider: first.instance, model: first.model, ...mergePolicies([first, ...rest].map(r => r.policy)) },
    }])),
  });
}

export function grafanaSettings(source: string): string {
  const header = `[${pluginSection}]`;
  const lines = source.split("\n");
  const start = lines.findIndex(line => line.trim() === header);
  if (start === -1) throw new Error(`grafana settings have no ${header} section`);
  const end = lines.findIndex((line, index) => index > start && line.trim().startsWith("["));
  const plugin = [header, `model_catalog = $__file{${catalogMount}/models.yaml}`, "access_mode = self-hosted", `${providerKeySetting} = ${backendKey}`];
  return [...lines.slice(0, start), ...plugin, "", ...(end === -1 ? [] : lines.slice(end))].join("\n");
}

export interface ProviderRejection {
  provider: string;
  evidence: string;
}

export function providerRejection(logs: string, routes: Route[]): ProviderRejection | undefined {
  for (const line of logs.split("\n")) {
    if (!line.includes("gateway plugin failed to start")) continue;
    const match = /providers\.([\w-]+)\.type \\?"([\w-]+)\\?" is unsupported/.exec(line);
    const rejected = match && routes.find(r => r.instance === match[1] && r.provider === match[2]);
    if (rejected) return { provider: rejected.provider, evidence: line };
  }
  return undefined;
}

interface ContainerState { Running: boolean; Status: string; ExitCode: number; OOMKilled: boolean; Error: string }

export class StackError extends Error {
  constructor(message: string, readonly evidence: Record<string, unknown>) { super(message); }
}

export interface StackOptions {
  image: Image;
  network: string;
  url: string;
  pluginDirectory: string;
  boots?: Stack["boots"];
  settingsSource: string;
  provisioningSource: string;
  routes: Route[];
  native?: { proxy: string; ca: string; env: Record<string, string> };
  trackSecrets?: (...secrets: string[]) => void;
  signal: AbortSignal;
  run?: Run;
  fetch?: typeof fetch;
}

export interface Stack {
  url: string;
  token: string;
  admitted: Route[];
  rejected: Map<string, ProviderRejection>;
  boots: Array<{ providers: string[]; outcome: string; image?: RunningImage }>;
  logs(since?: Date, until?: Date): Promise<string>;
  alive(): Promise<boolean>;
  close(): Promise<void>;
}

export async function startStack(options: StackOptions): Promise<Stack> {
  const run = options.run ?? command;
  const http = options.fetch ?? fetch;
  const name = `conformance-grafana-${randomUUID()}`;
  const adminPassword = randomUUID();
  const adminBasic = Buffer.from(`admin:${adminPassword}`).toString("base64");
  options.trackSecrets?.(adminPassword, adminBasic);
  const directory = realpathSync(mkdtempSync(join(tmpdir(), "gateway-conformance-stack-")));
  const rejected = new Map<string, ProviderRejection>();
  const boots: Stack["boots"] = options.boots ?? [];
  let admitted = options.routes;
  let running = false;
  const remove = async () => {
    if (!running) return;
    await removeContainer(name, run);
    running = false;
  };
  const logs = (window: string[] = [], signal?: AbortSignal) => run("docker", ["logs", ...window, name], { includeStderr: true, signal });
  const close = async () => {
    try { await remove(); } finally { rmSync(directory, { recursive: true, force: true }); }
  };
  try {
    stage(directory, options);
    for (;;) {
      const providers = [...new Set(admitted.map(r => r.provider))];
      if (!admitted.length) {
        return { url: "", token: "", admitted, rejected, boots, logs: async () => "", alive: async () => false, close };
      }
      writeFileSync(join(directory, "aigateway/models.yaml"), catalog(admitted), { mode: 0o644 });
      running = true;
      const boot: Stack["boots"][number] = { providers, outcome: "failed" };
      boots.push(boot);
      await run("docker", ["run", "--detach", "--name", name, ...imageArgs(options.image), "--network", options.network, "--network-alias", grafanaHost,
        "--env", `GF_PATHS_CONFIG=${settingsMount}`, "--env", `GF_SECURITY_ADMIN_PASSWORD=${adminPassword}`,
        "--env", "HTTP_PROXY=", "--env", "http_proxy=", "--env", "https_proxy=",
        "--env", "ALL_PROXY=", "--env", "all_proxy=",
        "--env", `HTTPS_PROXY=${options.native?.proxy ?? ""}`,
        "--env", `NO_PROXY=127.0.0.1,localhost,${replayHost}`,
        "--env", `no_proxy=127.0.0.1,localhost,${replayHost}`,
        ...(options.native ? [
          "--env", `GF_PLUGINS_FORWARD_HOST_ENV_VARS=${pluginID}`,
          "--env", `SSL_CERT_FILE=${catalogMount}/replay-ca.pem`,
          ...Object.entries(options.native.env).flatMap(([key, value]) => ["--env", `${key}=${value}`]),
        ] : []),
        "--env", `GF_PLUGINS_ALLOW_LOADING_UNSIGNED_PLUGINS=${pluginID}`, "--env", "GF_PLUGINS_PREINSTALL_DISABLED=true",
        "--env", "GF_ANALYTICS_REPORTING_ENABLED=false", "--env", "GF_ANALYTICS_CHECK_FOR_UPDATES=false", "--env", "GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES=false",
        "--volume", `${join(directory, "conformance.ini")}:${settingsMount}:ro,z`,
        "--volume", `${join(directory, "provisioning")}:${provisioningMount}:ro,z`,
        "--volume", `${join(directory, "aigateway")}:${catalogMount}:ro,z`,
        "--volume", `${options.pluginDirectory}:${pluginMount}:ro,z`,
        imageReference(options.image)], { signal: options.signal });
      boot.image = JSON.parse(await run("docker", ["inspect", "--format", '{"id":{{json .Image}},"manifest":{{json .ImageManifestDescriptor}}}', name], { signal: options.signal })) as RunningImage;
      verifyRunningImage(options.image, boot.image);
      const url = options.url;
      if (await waitForGrafana(name, url, run, http, options.signal)) {
        const token = await serviceAccountToken(url, adminBasic, http);
        options.trackSecrets?.(token);
        await waitForCatalog(url, token, admitted, http, options.signal);
        boot.outcome = "ready";
        const alive = async () => {
          try {
            const state = await inspect(name, run);
            if (!state.Running) return false;
            const response = await http(`${url}${routePrefix}/config`, {
              headers: { authorization: `Bearer ${token}` }, signal: AbortSignal.timeout(2_000),
            });
            await response.body?.cancel();
            return response.ok;
          } catch { return false; }
        };
        const scopedLogs: Stack["logs"] = async (since, until) => bounded(await logs([
          ...(since ? ["--since", since.toISOString()] : ["--tail", "500"]),
          ...(until ? ["--until", until.toISOString()] : []),
        ], options.signal));
        return { url, token, admitted, rejected, boots, logs: scopedLogs, alive, close };
      }
      options.signal.throwIfAborted();
      const output = await logs([], options.signal);
      options.signal.throwIfAborted();
      const state = await inspect(name, run);
      await remove();
      const rejection = !state.OOMKilled && !state.Error ? providerRejection(output, admitted) : undefined;
      if (!rejection) {
        throw new StackError(`grafana exited before readiness (exit ${state.ExitCode}); startup cause unclassified`, { state, logs: bounded(output), catalog: catalog(admitted) });
      }
      boot.outcome = `rejected ${rejection.provider}`;
      rejected.set(rejection.provider, rejection);
      admitted = admitted.filter(r => r.provider !== rejection.provider);
    }
  } catch (error) {
    if (!(error instanceof StackError) && running) {
      let output = "startup logs unavailable: canceled";
      if (!options.signal.aborted) {
        try { output = bounded(await logs([], options.signal)); }
        catch (logError) { output = `startup logs unavailable: ${logError}`; }
      }
      try { await close(); }
      catch (cleanupError) { throw new StackError(`gateway stack startup and cleanup failed: ${error}; ${cleanupError}`, { logs: output }); }
      throw new StackError(`gateway stack startup failed: ${error}`, { logs: output });
    }
    await close();
    throw error;
  }
}

function bounded(logs: string) {
  return logs.length > maxLogBytes ? logs.slice(-maxLogBytes) : logs;
}

function stage(directory: string, options: StackOptions) {
  chmodSync(directory, 0o755);
  for (const path of ["aigateway", "provisioning/plugins"]) mkdirSync(join(directory, path), { recursive: true, mode: 0o755 });
  if (options.native) cpSync(options.native.ca, join(directory, "aigateway/replay-ca.pem"));
  writeFileSync(join(directory, "conformance.ini"), grafanaSettings(options.settingsSource), { mode: 0o644 });
  writeFileSync(join(directory, "provisioning/plugins/apps.yaml"), options.provisioningSource, { mode: 0o644 });
}

async function inspect(name: string, run: Run): Promise<ContainerState> {
  return JSON.parse(await run("docker", ["inspect", "--format", "{{json .State}}", name])) as ContainerState;
}

export async function removeContainer(name: string, run: Run) {
  try {
    await run("docker", ["rm", "--force", name]);
  } catch (error) {
    if (!String(error).includes(`No such container: ${name}`)) throw error;
  }
}

async function waitForGrafana(name: string, url: string, run: Run, http: typeof fetch, signal: AbortSignal): Promise<boolean> {
  const deadline = Date.now() + startupTimeout;
  while (Date.now() < deadline) {
    signal.throwIfAborted();
    if (!(await inspect(name, run)).Running) return false;
    try {
      const response = await http(`${url}/api/health`, { signal: AbortSignal.timeout(2_000) });
      await response.body?.cancel();
      if (response.ok) return true;
    } catch (error) {
      if (signal.aborted) throw error;
    }
    await delay(pollInterval, undefined, { signal });
  }
  throw new Error("grafana readiness timed out");
}

async function serviceAccountToken(url: string, adminBasic: string, http: typeof fetch): Promise<string> {
  const authorization = `Basic ${adminBasic}`;
  const post = async (path: string, body: unknown) => {
    const response = await http(`${url}${path}`, { method: "POST", headers: { authorization, "content-type": "application/json" }, body: JSON.stringify(body), signal: AbortSignal.timeout(10_000) });
    const text = await response.text();
    if (!response.ok) throw new Error(`${path} returned ${response.status}: ${text.slice(0, 500)}`);
    return JSON.parse(text);
  };
  const account = await post("/api/serviceaccounts", { name: "conformance", role: "Viewer" }) as { id: number };
  const { key } = await post(`/api/serviceaccounts/${account.id}/tokens`, { name: "conformance" }) as { key?: string };
  if (typeof key !== "string" || !key) throw new Error("Grafana did not issue a service-account token");
  return key;
}

async function waitForCatalog(url: string, token: string, routes: Route[], http: typeof fetch, signal: AbortSignal) {
  const deadline = Date.now() + catalogTimeout;
  let last = "";
  while (Date.now() < deadline) {
    signal.throwIfAborted();
    try {
      const response = await http(`${url}${routePrefix}/config`, { headers: { authorization: `Bearer ${token}` }, signal: AbortSignal.timeout(5_000) });
      const body = await response.text();
      last = `${response.status} ${body.slice(0, 500)}`;
      if (response.ok) {
        const listed = new Set((JSON.parse(body) as { models: Array<{ id: string }> }).models.map(model => model.id));
        const missing = routes.filter(r => !listed.has(r.modelID)).map(r => r.modelID);
        if (!missing.length) return;
        last = `catalog is missing ${missing.length} model(s): ${missing.slice(0, 5).join(", ")}`;
      }
    } catch (error) {
      if (signal.aborted) throw error;
      last = String(error);
    }
    await delay(pollInterval, undefined, { signal });
  }
  throw new Error(`gateway catalog did not become ready: ${last}`);
}
