export const agents = {
  claude: {
    version: "2.1.326", api: "messages", host: "api.anthropic.com", secret: "ANTHROPIC_API_KEY", model: "claude-sonnet-4-6",
    small: "claude-haiku-4-5-20251001",
  },
  pi: {
    version: "1.8.0", api: "chat", host: "api.openai.com", secret: "OPENAI_API_KEY", model: "gpt-4.1-mini", small: "",
  },
  opencode: {
    version: "2.5.1", api: "chat", host: "api.openai.com", secret: "OPENAI_API_KEY", model: "gpt-4.1-mini", small: "gpt-4.1-nano",
  },
  codex: {
    version: "0.164.0", api: "responses", host: "api.openai.com", secret: "OPENAI_API_KEY", model: "gpt-5.4-mini", small: "",
  },
} as const;

export type Agent = keyof typeof agents;
export const openRouterHost = "openrouter.ai";
export const openRouterModel = "deepseek/deepseek-v4.1-flash";
export const codexSandboxMode = "danger-full-access";
export const marker = "gateway-conformance-sea-glass";
export const prompt = "Use your local read tool to read marker.txt. Reply with its exact contents and nothing else. Do not edit files, run network tools, or look elsewhere.";
export const maxRequests = 10;
export const maxRequestBytes = 512 * 1024;
export const maxOutputTokens = 4096;
export const maxFrameBytes = 3 * 1024 * 1024;

export interface AgentRun {
  agent: Agent;
  model: string;
  small: string;
  dummy: string;
  sha256: string;
  openRouter?: boolean;
}

export async function readFrames(stream: AsyncIterable<Buffer>, receive: (value: unknown) => void) {
  let pending = Buffer.alloc(0);
  for await (const chunk of stream) {
    let start = 0;
    for (let end = chunk.indexOf(10); end >= 0; end = chunk.indexOf(10, start)) {
      if (pending.length + end - start > maxFrameBytes) throw new Error("relay-frame-limit");
      const line = pending.length ? Buffer.concat([pending, chunk.subarray(start, end)]) : chunk.subarray(start, end);
      receive(JSON.parse(line.toString("utf8")));
      pending = Buffer.alloc(0);
      start = end + 1;
    }
    if (pending.length + chunk.length - start > maxFrameBytes) throw new Error("relay-frame-limit");
    if (start < chunk.length) pending = Buffer.concat([pending, chunk.subarray(start)]);
  }
  if (pending.length) throw new Error("relay-incomplete-frame");
}

export function recordObject(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
