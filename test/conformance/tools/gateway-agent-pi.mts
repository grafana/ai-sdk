import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Identity } from "./gateway-conformance-report.mts";
import { chatReadCatalogURL, chatReadDone, chatReadPrompt, type createChatReadWorkspace } from "./gateway-agent-chat-read.mts";

export const piRelease = {
  package: "@earendil-works/pi-coding-agent",
  version: "1.8.0",
  sourceRevision: "867444aa64f64a5dd69efe74a620530fa5fd37ea",
  integrity: "sha512-0ZsEDc+/Gl/ag6TNpPGecIWfC0DGsaVJonAT/8erGfBbSBwd8y/MQHZ+27uKT6SdWRsNjORQgcOz+dBILLep5g==",
  entrypoint: "dist/bundle/cli.js",
  node: ">=22.19.0",
  license: "MIT",
} as const;

export const piReadRow = {
  id: "agent/chat-read-marker/pi", lane: "agent", scenario: "chat-read-marker", client: "pi", clientVersion: piRelease.version,
  inboundAPI: "openai-chat-completions", nativeBackend: "openai-chat-completions", host: "platform-test-host", source: "synthetic",
} as const satisfies Identity;

export const piReadModel = "pi-read";
const provider = "grafana-ai-gateway";

export function piReadTool(file: string) {
  return { name: "read", arguments: { path: file } };
}

export function preparePiRead(workspace: ReturnType<typeof createChatReadWorkspace>, baseURL: string, token: string) {
  chatReadCatalogURL(baseURL);
  const home = join(workspace.root, "home");
  const agent = join(home, ".pi", "agent");
  const env = {
    HOME: home,
    PI_CODING_AGENT_DIR: agent,
    XDG_CONFIG_HOME: join(workspace.root, "config"),
    XDG_CACHE_HOME: join(workspace.root, "cache"),
    XDG_DATA_HOME: join(workspace.root, "data"),
    XDG_STATE_HOME: join(workspace.root, "state"),
    TMPDIR: join(workspace.root, "tmp"),
    GRAFANA_AI_GATEWAY_TOKEN: token,
  };
  for (const path of [env.XDG_CONFIG_HOME, env.XDG_CACHE_HOME, env.XDG_DATA_HOME, env.XDG_STATE_HOME, env.TMPDIR, agent]) {
    mkdirSync(path, { recursive: true, mode: 0o700 });
  }
  const config = { providers: { [provider]: {
    baseUrl: baseURL, api: "openai-completions", apiKey: "$GRAFANA_AI_GATEWAY_TOKEN",
    models: [{ id: piReadModel, name: "Pi Read", input: ["text"], reasoning: false, contextWindow: 16_384, maxTokens: 512 }],
  } } };
  writeFileSync(join(agent, "models.json"), JSON.stringify(config), { flag: "wx", mode: 0o600 });
  const settings = { compaction: { enabled: false }, cacheWarming: "off", enableAnalytics: false, retry: { enabled: false, provider: { maxRetries: 0 } } };
  writeFileSync(join(agent, "settings.json"), JSON.stringify(settings), { flag: "wx", mode: 0o600 });
  const args = ["--mode", "json", "--no-session", "--offline", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates",
    "--no-themes", "--no-context-files", "--tools", "read", "--model", `${provider}/${piReadModel}`, chatReadPrompt];
  return { cwd: workspace.cwd, env, args, tool: piReadTool(workspace.file) };
}

export function inspectPiRead({ stdout, code, signal }: { stdout: string; code: number | null; signal: NodeJS.Signals | null }, callID: string) {
  let started = false;
  let readStarted = false;
  let readCompleted = false;
  let terminal: "completed" | "model-error" | undefined;
  let settled = false;
  if (code !== 0 || signal !== null || Buffer.byteLength(stdout) > 128 * 1024 || !stdout.endsWith("\n")) return "invalid";
  try {
    for (const line of stdout.trimEnd().split("\n")) {
      const event = JSON.parse(line);
      if (settled || event === null || typeof event.type !== "string" || (terminal && event.type !== "agent_settled")) return "invalid";
      switch (event.type) {
        case "agent_start":
          if (started) return "invalid";
          started = true;
          break;
        case "tool_execution_start":
          if (!started || readStarted || event.toolName !== "read" || event.toolCallId !== callID) return "invalid";
          readStarted = true;
          break;
        case "tool_execution_end":
          if (!readStarted || readCompleted || event.toolName !== "read" || event.toolCallId !== callID || event.isError !== false) return "invalid";
          readCompleted = true;
          break;
        case "agent_end": {
          if (!started || !readCompleted || event.willRetry !== false || !Array.isArray(event.messages)) return "invalid";
          const final = event.messages.at(-1);
          if (final?.role !== "assistant") return "invalid";
          if (final.stopReason === "error") terminal = "model-error";
          if (final.stopReason === "stop" && Array.isArray(final.content) && final.content.length === 1 &&
              final.content[0]?.type === "text" && final.content[0].text === chatReadDone) terminal = "completed";
          if (!terminal) return "invalid";
          break;
        }
        case "agent_settled":
          if (!terminal || event.aborted !== false) return "invalid";
          settled = true;
          break;
      }
    }
  } catch { return "invalid"; }
  return settled && terminal ? terminal : "invalid";
}
