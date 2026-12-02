import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import { stringify } from "yaml";
import { normalizeRequestSnapshot, type RequestSnapshot } from "./common.mts";
import { replayAdapter } from "./replay.mts";

export interface PreparedNativeBackend {
  catalog: string;
  session: { requests: RequestSnapshot[]; errors: string[] };
  credentialMatched: () => boolean;
  evidence?: () => unknown;
  origins?: string[];
  disconnectURL?: string;
  close: () => Promise<void>;
}

type NativeProvider = "openai" | "openai-compatible" | "anthropic";
interface NativeLeg {
  provider: NativeProvider;
  model: string;
  providerName?: string;
  key?: string;
  role?: string;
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

export async function startNativeScript({ legs, replies, key, alias }: {
  legs: readonly [NativeLeg, ...NativeLeg[]]; replies: readonly NativeReply[]; key: string; alias: string;
}): Promise<Required<PreparedNativeBackend>> {
  for (const reply of replies) assert.ok(legs[reply.leg], `unknown native leg ${reply.leg}`);
  const servers: Server[] = [];
  const session = { requests: [] as RequestSnapshot[], errors: [] as string[] };
  const origins: string[] = [];
  const roles: string[] = [];
  let matches = 0;
  let served = 0;
  let closing = false;
  let heldResponse: Promise<boolean> | undefined;
  let prematureDisconnect = false;
  const close = async () => {
    closing = true;
    await Promise.all(servers.splice(0).map(server => new Promise<void>((resolve, reject) => {
      server.close(error => error ? reject(error) : resolve());
      server.closeAllConnections();
    })));
  };

  try {
    const providers: Record<string, object> = {};
    for (const [index, { provider, providerName, key: legKey = key, role = `leg-${index}` }] of legs.entries()) {
      const server = createServer({ requestTimeout: 10_000 }, async (req, res) => {
        if (index === 0 && req.method === "GET" && req.url === disconnectPath) {
          if (!heldResponse) { res.writeHead(409).end(); return; }
          heldResponse.then(disconnected => { if (!res.destroyed) res.writeHead(disconnected ? 204 : 409).end(); });
          return;
        }
        try {
          const chunks: Buffer[] = [];
          let size = 0;
          for await (const chunk of req) {
            size += chunk.length;
            assert.ok(size <= maxBodyBytes, "native request exceeded size limit");
            chunks.push(chunk);
          }
          const request = normalizeRequestSnapshot(provider, req, Buffer.concat(chunks).toString("utf8"));
          session.requests.push(request);
          roles.push(role);
          const attempt = session.requests.length;
          assert.equal(request.method, "POST", `native method on attempt ${attempt}`);
          assert.equal(request.path, paths[provider], `native path on attempt ${attempt}`);
          const credential = provider === "anthropic" ? req.headers["x-api-key"] : req.headers.authorization;
          assert.ok(credential === (provider === "anthropic" ? legKey : `Bearer ${legKey}`), `native credential role on attempt ${attempt}`);
          matches++;
          const reply = replies[attempt - 1];
          assert.ok(reply, `unexpected native attempt ${attempt}`);
          assert.equal(index, reply.leg, `native backend on attempt ${attempt}`);
          served++;
          if (reply.hold) {
            assert.ok(!heldResponse, "only one held native response is supported per row");
            heldResponse = new Promise<boolean>(resolve => {
              res.once("close", () => {
                prematureDisconnect = !closing && !res.writableEnded;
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
      providers[`replay${index}`] = {
        type: provider, ...(providerName ? { providerName } : {}), apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY",
        baseURL: origins[index] + replayAdapter(provider).basePath,
      };
    }
    const [primary, ...fallback] = legs.map(({ model }, index) => ({ provider: `replay${index}`, model }));
    const catalog = stringify({
      providers,
      models: { "public/conformance": { name: "Conformance", primary, ...(fallback.length ? { fallback } : {}), aliases: [alias] } },
    });
    return {
      catalog, session, origins,
      disconnectURL: origins[0] + disconnectPath,
      evidence: () => ({ roles: [...roles], held: !!heldResponse, prematureDisconnect }),
      credentialMatched: () => matches > 0 && matches === session.requests.length,
      close: async () => {
        await close();
        if (served !== replies.length) session.errors.push(`served ${served} of ${replies.length} native replies`);
      },
    };
  } catch (error) {
    await close();
    throw error;
  }
}
