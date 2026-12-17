import { spawn } from "node:child_process";

const commandTimeout = 30_000;
const maxCommandOutput = 4 * 1024 * 1024;
export const maxLogBytes = 64 * 1024;

export type Run = typeof command;

export function command(file: string, args: string[], options: { cwd?: string; input?: unknown; timeout?: number; signal?: AbortSignal; includeStderr?: boolean; onSpawn?: () => void; onStdout?: (data: Buffer) => void } = {}): Promise<string> {
  return new Promise((resolve, reject) => {
    const env = commandEnvironment();
    const child = spawn(file, args, { cwd: options.cwd, detached: process.platform !== "win32", env, stdio: ["pipe", "pipe", "pipe"] });
    if (options.onSpawn) child.once("spawn", options.onSpawn);
    const stdout: Buffer[] = [];
    const stderr: Buffer[] = [];
    let stdoutBytes = 0;
    let stderrBytes = 0;
    let failure: Error | undefined;
    let terminating = false;
    const kill = (error: Error) => {
      if (terminating) return;
      terminating = true;
      failure ??= error;
      if (child.pid) {
        try {
          if (process.platform === "win32") child.kill("SIGKILL");
          else process.kill(-child.pid, "SIGKILL");
        } catch (error) {
          if ((error as NodeJS.ErrnoException).code !== "ESRCH") failure = new Error(`${failure.message}; process cleanup failed: ${error}`);
        }
      }
    };
    const abort = () => kill(new Error("command canceled"));
    const timer = setTimeout(() => kill(new Error(`command timed out: ${file}`)), options.timeout ?? commandTimeout);
    options.signal?.addEventListener("abort", abort, { once: true });
    if (options.signal?.aborted) abort();
    child.stdout.on("data", (data: Buffer) => {
      stdoutBytes += data.length;
      if (stdoutBytes > maxCommandOutput) kill(new Error("command stdout exceeded limit"));
      else {
        stdout.push(data);
        if (!terminating) options.onStdout?.(data);
      }
    });
    child.stderr.on("data", (data: Buffer) => {
      stderrBytes += data.length;
      if (stderrBytes > maxCommandOutput) kill(new Error("command stderr exceeded limit"));
      else stderr.push(data);
    });
    child.on("error", error => { failure = error; });
    child.stdin.on("error", error => { failure ??= error; });
    child.on("close", code => {
      clearTimeout(timer);
      options.signal?.removeEventListener("abort", abort);
      const diagnostics = Buffer.concat(stderr).toString("utf8");
      if (failure || code !== 0) reject(new Error(`${failure?.message ?? `${file} exited ${code}`}\n${diagnostics.slice(-maxLogBytes)}`));
      else resolve(Buffer.concat(stdout).toString("utf8") + (options.includeStderr ? diagnostics : ""));
    });
    child.stdin.end(options.input === undefined ? undefined : JSON.stringify(options.input));
  });
}

export function commandEnvironment(): NodeJS.ProcessEnv {
  const env = Object.fromEntries(["PATH", "HOME", "TMPDIR", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "GOTOOLCHAIN", "GOCACHE", "GOMODCACHE"].flatMap(key => process.env[key] ? [[key, process.env[key]!]] : []));
  return { ...env, GOWORK: "off" };
}
