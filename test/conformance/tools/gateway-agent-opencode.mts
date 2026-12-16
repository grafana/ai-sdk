import { mkdirSync, writeFileSync } from "node:fs";
import { isAbsolute, join } from "node:path";

export const openCodeReadProfile = {
  id: "agent/chat-read-marker/opencode",
  release: {
    version: "2.5.1",
    sourceRevision: "d98c6c183c72d0f9aa66108721b2a27c04936df2",
    platform: "linux",
    arch: "arm64",
    url: "https://github.com/anomalyco/opencode/releases/download/v2.5.1/opencode-linux-arm64.tar.gz",
    size: 132_082_464,
    sha256: "6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372",
    executable: "opencode",
  },
  markerFile: "note.txt",
} as const;

const provider = "grafana-ai-gateway";
const tokenEnv = "GRAFANA_AI_GATEWAY_TOKEN";
const catalogBase = /^http:\/\/127\.0\.0\.1:([1-9][0-9]{0,4})\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/modelcatalogs\/[a-z0-9-]+\/v1$/;

export function openCodeLaunch(baseURL: string, model: string, prompt: string) {
  const port = Number(catalogBase.exec(baseURL)?.[1]);
  if (!(port > 0 && port <= 65535)) throw new Error("OpenCode requires a loopback catalog Chat base URL");
  if (!/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/.test(model)) throw new Error("OpenCode requires a static test model ID");
  return {
    configPath: "opencode/opencode.json",
    config: {
      share: "disabled",
      automations: false,
      snapshots: false,
      agents: { title: { disabled: true } },
      permissions: [
        { action: "*", resource: "*", effect: "deny" },
        { action: "read", resource: openCodeReadProfile.markerFile, effect: "allow" },
      ],
      policies: [
        { action: "provider.use", resource: "*", effect: "deny" },
        { action: "provider.use", resource: provider, effect: "allow" },
      ],
      providers: {
        [provider]: {
          name: "Grafana AI Gateway",
          package: "@opencode/ai/providers/openai-compatible",
          settings: { baseURL, apiKey: `{env:${tokenEnv}}` },
          models: { [model]: { name: model } },
        },
      },
    },
    env: { OPENCODE_DISABLE_AUTOUPDATE: "1", OPENCODE_DISABLE_MODELS_FETCH: "1", OPENCODE_CONFIG_PROJECT_DISABLE: "1" },
    tokenEnv,
    tool: { name: "read", arguments: { path: openCodeReadProfile.markerFile } },
    args: ["run", "--standalone", "--format", "json", "--agent", "build", "--model", `${provider}/${model}`, "--", prompt],
  };
}

export function prepareOpenCodeRead(
  workspace: { root: string; cwd: string }, baseURL: string, model: string, prompt: string, token: string,
) {
  if (!isAbsolute(workspace.root) || workspace.cwd !== join(workspace.root, "workspace")) {
    throw new Error("OpenCode requires an isolated workspace root");
  }
  if (!/^glsa_[A-Za-z0-9_-]+$/.test(token)) throw new Error("OpenCode requires an ephemeral Gateway bearer token");
  const launch = openCodeLaunch(baseURL, model, prompt);
  const dirs = {
    HOME: join(workspace.root, "home"),
    XDG_CONFIG_HOME: join(workspace.root, "config"),
    XDG_CACHE_HOME: join(workspace.root, "cache"),
    XDG_DATA_HOME: join(workspace.root, "data"),
    XDG_STATE_HOME: join(workspace.root, "state"),
    TMPDIR: join(workspace.root, "tmp"),
  };
  for (const dir of Object.values(dirs)) mkdirSync(dir, { mode: 0o700 });
  mkdirSync(join(dirs.XDG_CONFIG_HOME, "opencode"), { mode: 0o700 });
  writeFileSync(join(dirs.XDG_CONFIG_HOME, launch.configPath), JSON.stringify(launch.config), { flag: "wx", mode: 0o600 });
  return { cwd: workspace.cwd, args: launch.args, env: { ...dirs, ...launch.env, [launch.tokenEnv]: token } };
}

const maxStdoutBytes = 1024 * 1024;

function record(value: unknown): Record<string, unknown> | undefined {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

export function inspectOpenCodeResult(
  result: { stdout: string; exitCode: number | null; signal: string | null; outputIncomplete: boolean },
  expected: { callID: string; reply: string; rejectionStatus: number },
) {
  const steps: { id: string; finished: boolean }[] = [];
  let sessionID: string | undefined;
  let completedRead = false;
  let finalText: string | undefined;
  let httpError = false;
  const observation = (outcome: "completed" | "rejected" | "invalid") => ({
    outcome, stepsStarted: steps.length, stepsFinished: steps.filter(step => step.finished).length,
    completedRead, finalReply: finalText === expected.reply, httpError,
  });
  if (result.outputIncomplete || result.signal !== null || result.exitCode === null ||
      !result.stdout.endsWith("\n") || Buffer.byteLength(result.stdout) > maxStdoutBytes) return observation("invalid");

  for (const line of result.stdout.slice(0, -1).split("\n")) {
    let event: Record<string, unknown> | undefined;
    try { event = record(JSON.parse(line)); }
    catch { return observation("invalid"); }
    if (!event || typeof event.sessionID !== "string" || !event.sessionID || httpError) return observation("invalid");
    sessionID ??= event.sessionID;
    if (event.sessionID !== sessionID) return observation("invalid");
    if (event.type === "error") {
      const error = record(event.error);
      if (!steps[0]?.finished || steps[1]?.finished !== false || finalText !== undefined ||
          error?.status !== expected.rejectionStatus || error.type !== "provider.invalid-request" ||
          typeof error.message !== "string" || !error.message) return observation("invalid");
      httpError = true;
      continue;
    }
    const part = record(event.part);
    if (!part || part.sessionID !== sessionID || typeof part.messageID !== "string" || !part.messageID) return observation("invalid");
    const index = steps.findIndex(step => step.id === part.messageID);
    switch (event.type) {
      case "step_start":
        if (part.type !== "step-start" || index !== -1 || steps.length >= 2 || steps.at(-1)?.finished === false) {
          return observation("invalid");
        }
        steps.push({ id: part.messageID, finished: false });
        break;
      case "tool_use": {
        const state = record(part.state);
        if (part.type !== "tool" || index !== 0 || completedRead || part.tool !== "read" ||
            part.id !== expected.callID || state?.status !== "completed" ||
            record(state.input)?.path !== openCodeReadProfile.markerFile) return observation("invalid");
        completedRead = true;
        break;
      }
      case "text":
        if (part.type !== "text" || index !== 1 || typeof part.text !== "string") return observation("invalid");
        finalText = (finalText ?? "") + part.text;
        if (!expected.reply.startsWith(finalText)) return observation("invalid");
        break;
      case "step_finish":
        if (part.type !== "step-finish" || index < 0 || steps[index].finished ||
            part.reason !== (index === 0 ? "tool-calls" : "stop")) return observation("invalid");
        steps[index].finished = true;
        break;
      default:
        return observation("invalid");
    }
  }
  if (completedRead && httpError && result.exitCode === 1) return observation("rejected");
  if (completedRead && !httpError && result.exitCode === 0 && steps[1]?.finished && finalText === expected.reply) {
    return observation("completed");
  }
  return observation("invalid");
}
