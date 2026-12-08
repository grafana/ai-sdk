import assert from "node:assert/strict";
import { createServer, type Server, type ServerResponse } from "node:http";
import { stringify } from "yaml";
import { normalizeRequestSnapshot } from "./common.mts";
import { replayAdapter, type ReplaySession } from "./replay.mts";

export interface PreparedNativeBackend {
  catalog: string;
  session: ReplaySession;
  stray?: readonly string[];
  credentialMatched: () => boolean;
  evidence?: () => unknown;
  origins?: string[];
  disconnectURL?: string;
  attemptsURL?: string;
  abortObserverURL?: string;
  beginCleanup?: () => void;
  close: () => Promise<void>;
}

type NativeProvider = "openai" | "openai-compatible" | "anthropic";
interface NativeLeg {
  provider: NativeProvider;
  model: string;
  providerName?: string;
  key?: string;
  role?: string;
  useMaxCompletionTokens?: boolean;
}

export interface NativeReply {
  leg: number;
  status: number;
  contentType: "application/json" | "text/event-stream";
  body: string;
  hold?: "after-content" | "before-headers";
}

const paths = { openai: "/v1/responses", "openai-compatible": "/v1/chat/completions", anthropic: "/v1/messages" };
const maxBodyBytes = 256 * 1024;

export function jsonReply(body: unknown, leg = 0, status = 200): NativeReply {
  return { leg, status, contentType: "application/json", body: JSON.stringify(body) };
}

export function sseReply(body: string, leg = 0): NativeReply {
  return { leg, status: 200, contentType: "text/event-stream", body };
}

const disconnectPath = "/_conformance/disconnect";
const attemptsPath = "/_conformance/attempts";

export type NativeTopology = "separate" | "shared-endpoint" | "shared-provider";

export async function startNativeScript({ legs, replies, key, alias, topology = "separate" }: {
  legs: readonly [NativeLeg, ...NativeLeg[]]; replies: readonly NativeReply[]; key: string; alias: string;
  topology?: NativeTopology;
}) {
  const shared = topology !== "separate";
  if (shared) assert.ok(legs.every(leg => leg.provider === legs[0].provider), "shared native endpoint requires one dialect");
  for (const reply of replies) assert.ok(legs[reply.leg], `unknown native leg ${reply.leg}`);
  const servers: Server[] = [];
  const requests: (ReplaySession["requests"][number] | undefined)[] = [];
  const session: ReplaySession = {
    requestCount: 0, errors: [],
    get requests() { return requests.filter(request => request !== undefined); },
  };
  const origins: string[] = [];
  const roles: string[] = [];
  let matches = 0;
  let served = 0;
  let closing = false;
  let heldResponse: Promise<boolean> | undefined;
  let prematureDisconnect = false;
  let armed = false;
  let downstreamAbortObserved = false;
  let holdMode: NativeReply["hold"];
  let held: ServerResponse | undefined;
  const close = async () => {
    closing = true;
    await Promise.all(servers.splice(0).map(server => new Promise<void>((resolve, reject) => {
      server.close(error => error ? reject(error) : resolve());
      server.closeAllConnections();
    })));
  };

  try {
    const providers: Record<string, object> = {};
    for (const [index, { provider }] of (shared ? [legs[0]] : legs).entries()) {
      const server = createServer({ requestTimeout: 10_000 }, async (req, res) => {
        if (index === 0 && req.method === "GET" && req.url === attemptsPath) {
          res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify(session.requestCount));
          return;
        }
        if (index === 0 && req.url === disconnectPath) {
          const stillOpen = !closing && !!held?.socket && !held.destroyed && !held.writableEnded && !held.socket.destroyed;
          if (req.method === "HEAD") {
            armed = holdMode === "after-content" && stillOpen;
            res.writeHead(armed ? 204 : 409).end();
            return;
          }
          if (req.method === "POST") {
            downstreamAbortObserved ||= armed && stillOpen;
            res.writeHead(downstreamAbortObserved ? 204 : 409).end();
            return;
          }
          if (req.method === "GET") {
            if (!heldResponse) { res.writeHead(409).end(); return; }
            heldResponse.then(disconnected => { if (!res.destroyed) res.writeHead(disconnected ? 204 : 409).end(); });
            return;
          }
        }
        const attempt = ++session.requestCount;
        try {
          const chunks: Buffer[] = [];
          let size = 0;
          for await (const chunk of req) {
            size += chunk.length;
            assert.ok(size <= maxBodyBytes, "native request exceeded size limit");
            chunks.push(chunk);
          }
          const bodyJSON = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(Buffer.concat(chunks));
          const request = normalizeRequestSnapshot(provider, req, bodyJSON);
          requests[attempt - 1] = { ...request, bodyJSON };
          const reply = replies[attempt - 1];
          const legIndex = shared ? reply?.leg ?? index : index;
          const { key: legKey = key, role = `leg-${legIndex}` } = legs[legIndex];
          roles.push(role);
          assert.equal(request.method, "POST", `native method on attempt ${attempt}`);
          assert.equal(request.path, paths[provider], `native path on attempt ${attempt}`);
          const credential = provider === "anthropic" ? req.headers["x-api-key"] : req.headers.authorization;
          assert.ok(credential === (provider === "anthropic" ? legKey : `Bearer ${legKey}`), `native credential role on attempt ${attempt}`);
          matches++;
          assert.ok(reply, `unexpected native attempt ${attempt}`);
          if (shared) assert.equal((request.body as { model?: string }).model, legs[legIndex].model, `native model on attempt ${attempt}`);
          else assert.equal(index, reply.leg, `native backend on attempt ${attempt}`);
          served++;
          if (reply.hold) {
            assert.ok(!heldResponse, "only one held native response is supported per row");
            holdMode = reply.hold;
            held = res;
            heldResponse = new Promise<boolean>(resolve => {
              res.once("close", () => {
                held = undefined;
                prematureDisconnect = !closing && !res.writableEnded && (holdMode === "before-headers" || downstreamAbortObserved);
                resolve(prematureDisconnect);
              });
            });
          }
          if (reply.hold !== "before-headers") {
            res.writeHead(reply.status, { "Content-Type": reply.contentType, "Cache-Control": "no-cache" });
            if (reply.hold === "after-content") res.write(reply.body);
            else res.end(reply.body);
          }
        } catch (error) {
          session.errors.push(String(error));
          res.writeHead(400).end("Unexpected native request");
        }
      });
      await new Promise<void>((resolve, reject) => {
        server.once("error", reject);
        server.listen(0, "127.0.0.1", () => { server.removeListener("error", reject); resolve(); });
      });
      servers.push(server);
      const address = server.address();
      assert.ok(address && typeof address !== "string", "missing native listener address");
      origins.push(`http://127.0.0.1:${address.port}`);
    }
    function providerID(index: number) { return `replay${topology === "shared-provider" ? 0 : index}`; }
    for (const [index, { provider, providerName, useMaxCompletionTokens }] of legs.entries()) {
      if (topology === "shared-provider" && index > 0) break;
      providers[providerID(index)] = {
        type: provider, ...(providerName ? { providerName } : {}), ...(useMaxCompletionTokens ? { useMaxCompletionTokens } : {}), apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY",
        baseURL: origins[shared ? 0 : index] + replayAdapter(provider).basePath,
      };
    }
    const [primary, ...fallback] = legs.map(({ model }, index) => ({ provider: providerID(index), model }));
    const catalog = stringify({
      providers,
      models: { "public/conformance": { name: "Conformance", primary, ...(fallback.length ? { fallback } : {}), aliases: [alias] } },
    });
    return {
      catalog, session, origins,
      disconnectURL: origins[0] + disconnectPath,
      attemptsURL: origins[0] + attemptsPath,
      abortObserverURL: replies.some(reply => reply.hold === "after-content") ? origins[0] + disconnectPath : undefined,
      evidence: () => ({ roles: [...roles], held: !!heldResponse, downstreamAbortObserved, prematureDisconnect }),
      beginCleanup: () => { closing = true; },
      credentialMatched: () => matches > 0 && matches === session.requestCount,
      close: async () => {
        await close();
        if (served !== replies.length) session.errors.push(`served ${served} of ${replies.length} native replies`);
      },
    };
  } catch (error) {
    try { await close(); }
    catch (cleanupError) { throw new Error(`${error}\nnative script setup cleanup: ${cleanupError}`, { cause: error }); }
    throw error;
  }
}
