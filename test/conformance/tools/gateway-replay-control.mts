import { setTimeout as delay } from "node:timers/promises";
import { Pool } from "undici";
import type { ReplayCommand } from "./gateway-replay-sidecar.mts";

export const replayControlPort = 33201;
const maxResponseBytes = 4 * 1024 * 1024;

export function openReplayControl(url: string, token: string, connections: number) {
  const pool = new Pool(url, { connections, keepAliveTimeout: 30_000 });
  async function request<T>(input?: ReplayCommand, parent?: AbortSignal): Promise<T> {
    const timeout = AbortSignal.timeout(30_000);
    const signal = parent ? AbortSignal.any([parent, timeout]) : timeout;
    const { body, statusCode } = await pool.request({
      path: "/", method: input ? "POST" : "GET", idempotent: input === undefined, signal,
      headers: { authorization: `Bearer ${token}`, ...(input ? { "content-type": "application/json" } : {}) },
      body: input ? JSON.stringify(input) : undefined,
    });
    const chunks: Buffer[] = [];
    let size = 0;
    for await (const chunk of body) {
      size += chunk.length;
      if (size > maxResponseBytes) {
        body.destroy();
        throw new Error("replay control response exceeded limit");
      }
      chunks.push(chunk);
    }
    const data = Buffer.concat(chunks).toString("utf8");
    if (statusCode !== 200) throw new Error(`replay control returned ${statusCode}: ${data.slice(-64 * 1024)}`);
    return JSON.parse(data) as T;
  }
  return {
    request,
    async ready(signal: AbortSignal) {
      const startup = AbortSignal.any([signal, AbortSignal.timeout(6_000)]);
      let lastFailure: unknown;
      while (!startup.aborted) {
        try { await request(undefined, startup); return; }
        catch (error) { if (!startup.aborted) lastFailure = error; }
        try { await delay(50, undefined, { signal: startup }); }
        catch { break; }
      }
      throw new Error(`replay control was not ready: ${lastFailure ?? startup.reason}`);
    },
    close: () => pool.destroy(),
  };
}
