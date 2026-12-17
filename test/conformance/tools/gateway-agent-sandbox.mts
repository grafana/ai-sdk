import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { networkInterfaces } from "node:os";
import { agents, codexSandboxMode, marker, maxRequests, maxRequestBytes, maxOutputTokens, prompt, readFrames, recordObject, type AgentRun } from "./gateway-agent-profiles.mts";

const agentBinary = (agent: AgentRun["agent"]) => `/opt/tools/${agent === "pi" ? "pi/pi" : agent}`;
const home = "/tmp/agent-home";
const workspace = "/tmp/workspace";
const env = { PATH: "/usr/local/bin:/usr/bin:/bin", HOME: home, XDG_CONFIG_HOME: `${home}/config`, XDG_DATA_HOME: `${home}/data`, TMPDIR: "/tmp", LANG: "C.UTF-8" };
const write = (value: object) => process.stdout.write(JSON.stringify(value) + "\n");

async function exec(binary: string, args: string[], overrides: Record<string, string> = {}) {
  const child = spawn(binary, args, { cwd: workspace, env: { ...env, ...overrides }, stdio: ["ignore", "pipe", "pipe"] });
  let stdout = "";
  let size = 0;
  for (const stream of [child.stdout, child.stderr]) stream.on("data", (bytes: Buffer) => {
    size += bytes.length;
    if (size > 512 * 1024) child.kill("SIGKILL");
    else if (stream === child.stdout) stdout += bytes.toString("utf8");
  });
  return await new Promise<{ code: number | null; stdout: string }>((resolve, reject) => {
    child.once("error", reject);
    child.once("close", code => resolve({ code, stdout }));
  });
}

async function profile({ agent, model, small, dummy }: AgentRun, origin: string): Promise<{ args: string[]; overrides: Record<string, string> }> {
  const chat = `${origin}/v1`;
  const modelRef = `capture/${model}`;
  switch (agent) {
    case "claude": return {
      args: ["-p", "--setting-sources", "", "--strict-mcp-config", "--mcp-config", '{"mcpServers":{}}', "--tools", "Read", "--allowedTools", "Read(./marker.txt)", "--permission-mode", "dontAsk",
        "--no-session-persistence", "--max-turns", "3", "--output-format", "json", prompt],
      overrides: { CLAUDE_CONFIG_DIR: `${home}/.claude`, DISABLE_AUTOUPDATER: "1", CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
        CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: "1", ANTHROPIC_BASE_URL: origin, ANTHROPIC_AUTH_TOKEN: dummy, ANTHROPIC_MODEL: model,
        ANTHROPIC_DEFAULT_HAIKU_MODEL: small, CLAUDE_CODE_MAX_OUTPUT_TOKENS: String(maxOutputTokens), MAX_THINKING_TOKENS: "1024" },
    };
    case "pi": {
      const dir = `${home}/pi`;
      await mkdir(dir);
      await writeFile(`${dir}/models.json`, JSON.stringify({ providers: { capture: { baseUrl: chat, api: "openai-completions", apiKey: "$CAPTURE_KEY",
        models: [{ id: model, name: model, input: ["text"], reasoning: false, contextWindow: 128_000, maxTokens: maxOutputTokens }] } } }));
      return { args: ["-p", "--no-session", "--provider", "capture", "--model", model, "--tools", "read", prompt], overrides: { PI_CODING_AGENT_DIR: dir, CAPTURE_KEY: dummy } };
    }
    case "opencode": {
      const config = `${home}/opencode.json`;
      await writeFile(config, JSON.stringify({ model: modelRef, small_model: `capture/${small}`, autoupdate: false, permission: { "*": "deny", read: "allow" },
        providers: { capture: { name: "Capture", package: "@opencode/ai/providers/openai-compatible", settings: { baseURL: chat, apiKey: dummy },
          models: Object.fromEntries([model, small].map(id => [id, { name: id, limit: { context: 128_000, output: maxOutputTokens } }])) } } }));
      return { args: ["run", "--model", modelRef, "--format", "json", prompt], overrides: { OPENCODE_CONFIG: config, OPENCODE_DISABLE_MODELS_FETCH: "true", OPENCODE_DISABLE_AUTOUPDATE: "true", OPENCODE_EXPERIMENTAL_OUTPUT_TOKEN_MAX: String(maxOutputTokens) } };
    }
    case "codex": {
      const dir = `${home}/codex`;
      await mkdir(dir);
      await writeFile(`${dir}/config.toml`, `model_provider = "capture"\nmodel = ${JSON.stringify(model)}\ndisable_response_storage = true\napproval_policy = "never"\nweb_search = "cached"\nsandbox_mode = "${codexSandboxMode}"\n[model_providers.capture]\nname = "Capture"\nbase_url = ${JSON.stringify(chat)}\nenv_key = "CAPTURE_KEY"\nwire_api = "responses"\nsupports_websockets = false\n[model_providers.capture.capabilities]\nexternal_web_access = false\n`);
      return { args: ["exec", "--skip-git-repo-check", "--ephemeral", "--json", prompt], overrides: { CODEX_HOME: dir, CAPTURE_KEY: dummy } };
    }
  }
}

const waiting = new Map<number, (value: Record<string, unknown>) => void>();

async function run(input: AgentRun) {
  const stat = await readFile("/proc/self/status", "utf8");
  if (process.getuid?.() !== 65532 || !/^CapEff:\s+0+$/m.test(stat) || !/^NoNewPrivs:\s+1$/m.test(stat) ||
      Object.entries(networkInterfaces()).some(([name, addresses]) => name !== "lo" || addresses?.some(address => !address.internal))) throw new Error("confinement");
  const binary = agentBinary(input.agent);
  const hash = createHash("sha256");
  for await (const bytes of createReadStream(binary)) hash.update(bytes);
  if (hash.digest("hex") !== input.sha256) throw new Error("artifact");
  await mkdir(home, { mode: 0o700 });
  await mkdir(workspace, { mode: 0o700 });
  await writeFile(`${workspace}/marker.txt`, marker + "\n", { mode: 0o444 });
  const version = await exec(binary, ["--version"]);
  if (version.code !== 0 || !version.stdout.split(/\s+/).map(part => part.replace(/^v/, "")).includes(agents[input.agent].version)) throw new Error("version");
  let requests = 0;
  const server = createServer((req, res) => {
    void (async () => {
      const id = ++requests;
      if (id > maxRequests) throw new Error("request-count");
      const chunks: Buffer[] = [];
      let size = 0;
      for await (const bytes of req) {
        size += bytes.length;
        if (size > maxRequestBytes) throw new Error("request-size");
        chunks.push(bytes);
      }
      const response = await new Promise<Record<string, unknown>>(resolve => {
        waiting.set(id, resolve);
        write({ id, method: req.method, path: req.url, headers: req.headers, body: Buffer.concat(chunks).toString("base64") });
      });
      res.writeHead(response.status as number, response.headers as Record<string, string>).end(Buffer.from(response.body as string, "base64"));
    })().catch(() => res.destroy());
  });
  await new Promise<void>(resolve => server.listen(0, "127.0.0.1", resolve));
  try {
    const address = server.address();
    if (!address || typeof address === "string") throw new Error("listener");
    const { args, overrides } = await profile(input, `http://127.0.0.1:${address.port}`);
    write({ ready: true });
    const result = await exec(binary, args, overrides);
    write({ exit: result.code, marker: result.stdout.includes(marker), requests });
  } finally {
    server.closeAllConnections();
    server.close();
  }
}

let started = false;
void readFrames(process.stdin, frame => {
  if (!recordObject(frame)) throw new Error("relay");
  if (!started) {
    started = true;
    void run(frame as unknown as AgentRun).catch(error => {
      write({ failed: ["confinement", "artifact", "version", "listener"].includes(error.message) ? error.message : "sandbox" });
      process.stdin.pause();
      process.exitCode = 1;
    });
  } else {
    const id = frame.id as number;
    const reply = waiting.get(id);
    waiting.delete(id);
    reply?.(frame);
  }
}).catch(() => { process.exitCode = 1; process.stdin.destroy(); });
