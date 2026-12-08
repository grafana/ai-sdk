import { spawn } from "node:child_process";
import { createInterface } from "node:readline";

export async function startCatalogProxy(driver: string, origin: string, ca: string, secret: string, signal: AbortSignal) {
  signal.throwIfAborted();
  const child = spawn(driver, ["catalog-proxy", origin, ca], {
    env: { PATH: process.env.PATH, GORACE: "halt_on_error=1" },
    stdio: ["pipe", "pipe", "pipe"],
  });
  let stderr = "";
  let error: Error | undefined;
  const exited = new Promise<number | null>(resolve => child.once("close", resolve));
  child.on("error", value => { error = value; });
  child.stdin.on("error", value => { error ??= value; });
  child.stderr.setEncoding("utf8").on("data", (chunk: string) => { stderr = (stderr + chunk).slice(-64 * 1024); });
  const lines = createInterface({ input: child.stdout });
  async function close() {
    child.stdin.end();
    const timer = setTimeout(() => child.kill("SIGKILL"), 5_000);
    const code = await exited;
    clearTimeout(timer);
    if (error) throw error;
    if (code !== 0 || stderr.includes("WARNING: DATA RACE")) throw new Error(`catalog proxy failed (exit ${code})\n${stderr}`);
  }
  try {
    const url = await new Promise<string>((resolve, reject) => {
      const timer = setTimeout(() => done(new Error("catalog proxy startup timed out")), 5_000);
      const abort = () => done(new Error("catalog proxy startup canceled"));
      const earlyExit = () => done(new Error("catalog proxy exited before readiness"));
      const line = (data: string) => {
        try {
          const url = new URL(JSON.parse(data));
          if (url.protocol !== "http:" || url.hostname !== "127.0.0.1") throw new Error("invalid catalog proxy listener");
          done(undefined, url.origin);
        } catch (error) { done(error); }
      };
      const done = (error?: unknown, url?: string) => {
        clearTimeout(timer);
        child.removeListener("close", earlyExit);
        lines.removeListener("line", line);
        signal.removeEventListener("abort", abort);
        if (url) resolve(url); else reject(error);
      };
      lines.once("line", line);
      child.once("close", earlyExit);
      signal.addEventListener("abort", abort, { once: true });
    });
    return { url, ca, secret, close };
  } catch (error) {
    await close().catch(() => {});
    throw error;
  } finally {
    lines.close();
    child.stdout.resume();
  }
}
