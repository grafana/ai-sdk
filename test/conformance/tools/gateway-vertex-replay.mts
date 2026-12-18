import { generateKeyPairSync, randomUUID, verify } from "node:crypto";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { startNativeProviderProxy } from "../../../ai-gateway/test/providerwire-v4/native-provider-proxy.ts";
import { localGatewayCertificate, nativeProxyEnvironment } from "./gateway-native-replay.mts";
import { check, type RecordingCase } from "./inbound-record-case.mts";
import { vertexOAuthHost, vertexRecordingClient } from "./inbound-record-sdk.mts";
import { listenLocal, nativeHost } from "./inbound-record-transport.mts";

export async function startCapturedVertexReplay(plan: RecordingCase, replayURL: string, mounted: boolean, signal: AbortSignal) {
  check(plan.backend.provider === "vertex", "Vertex replay requires a Vertex backend");
  const email = "vertex-replay@example.invalid";
  const token = `vertex-replay-${randomUUID()}`;
  const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const credential = JSON.stringify({ type: "service_account", client_email: email, private_key: privateKey.export({ type: "pkcs8", format: "pem" }) });
  const oauth = await listenLocal((req, res) => {
    void (async () => {
      check(req.method === "POST" && req.url === "/token", "unexpected replay OAuth route");
      const chunks: Buffer[] = [];
      let length = 0;
      for await (const chunk of req) {
        length += chunk.length;
        check(length <= 16 * 1024, "replay OAuth body exceeds the limit");
        chunks.push(chunk);
      }
      const form = new URLSearchParams(Buffer.concat(chunks).toString("utf8"));
      const [header, payload, signature, ...rest] = (form.get("assertion") ?? "").split(".");
      check(form.get("grant_type") === "urn:ietf:params:oauth:grant-type:jwt-bearer" && signature && !rest.length &&
        verify("sha256", Buffer.from(`${header}.${payload}`), publicKey, Buffer.from(signature, "base64url")), "unexpected replay OAuth assertion");
      const claims = JSON.parse(Buffer.from(payload, "base64url").toString("utf8"));
      check(claims.iss === email && claims.aud === `https://${vertexOAuthHost}/token` &&
        claims.scope === "https://www.googleapis.com/auth/cloud-platform", "unexpected replay OAuth claims");
      res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ access_token: token, token_type: "Bearer", expires_in: 3600 }));
    })().catch(() => res.writeHead(400).end());
  });
  let dir: string | undefined;
  let proxy: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
  async function close() {
    try { await proxy?.stop(); }
    finally {
      try { await oauth.close(); }
      finally { if (dir) rmSync(dir, { recursive: true, force: true }); }
    }
  }
  try {
    if (!mounted) return { token, vertex: vertexRecordingClient(plan.backend, credential, oauth.origin, signal), close };
    const host = nativeHost(plan);
    const tls = localGatewayCertificate([host, vertexOAuthHost]);
    dir = mkdtempSync(join(tmpdir(), "conformance-vertex-replay-"));
    const cert = join(dir, "proxy.pem");
    writeFileSync(cert, tls.cert, { mode: 0o600 });
    proxy = await startNativeProviderProxy({ [`${host}:443`]: replayURL, [`${vertexOAuthHost}:443`]: oauth.origin }, tls);
    return { token, env: { ...nativeProxyEnvironment(proxy.url, cert), VERTEX_SERVICE_ACCOUNT_KEY: credential }, close };
  } catch (error) {
    await close();
    throw error;
  }
}
