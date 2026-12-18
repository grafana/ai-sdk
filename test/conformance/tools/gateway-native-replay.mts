import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import type { IncomingMessage } from "node:http";
import { nativeProxyCertificate, nativeProxyEnvironment, startNativeProviderProxy } from "../../../ai-gateway/test/providerwire-v4/native-provider-proxy.ts";
import { verifiesConverseSignature } from "../../../ai-gateway/test/providerwire-v4/native-bedrock.ts";
import { bedrockAuthority, bedrockRegion, openAIAuthority } from "./gateway-runtime.mts";
import { RecordingError } from "./inbound-record-case.mts";

export { nativeProxyCertificate, nativeProxyEnvironment };

export function localGatewayCertificate(hosts: string[]) {
  try {
    const pem = execFileSync("openssl", ["req", "-x509", "-new", "-newkey", "rsa:2048", "-nodes", "-keyout", "-", "-sha256", "-days", "1",
      "-subj", "/CN=conformance-recorder", "-addext", `subjectAltName=${hosts.map(host => `DNS:${host}`).join(",")}`], {
      encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], env: { PATH: process.env.PATH, TMPDIR: process.env.TMPDIR }, timeout: 10_000,
    });
    const key = pem.match(/-----BEGIN (?:RSA )?PRIVATE KEY-----[\s\S]+?-----END (?:RSA )?PRIVATE KEY-----/)?.[0];
    const cert = pem.match(/-----BEGIN CERTIFICATE-----[\s\S]+?-----END CERTIFICATE-----/)?.[0];
    if (!key || !cert) throw new Error("missing Gateway PEM material");
    return { cert, key };
  } catch { throw new RecordingError("could not create a local Gateway capture certificate with openssl"); }
}

export function redactReplaySecrets(value: string, secrets: string[]) {
  return secrets.reduce((text, secret) => secret ? text.replaceAll(secret, "<redacted>") : text, value);
}

export function bedrockReplayCredentials() {
  return {
    AWS_ACCESS_KEY_ID: `AKID${randomBytes(8).toString("hex").toUpperCase()}`,
    AWS_SECRET_ACCESS_KEY: randomBytes(20).toString("hex"),
    AWS_SESSION_TOKEN: randomBytes(20).toString("hex"),
    AWS_EC2_METADATA_DISABLED: "true",
  };
}

export type BedrockReplayCredentials = ReturnType<typeof bedrockReplayCredentials>;

export function checkBedrockRequest(request: Pick<IncomingMessage, "headers" | "method" | "url">, bodyBytes: Buffer,
  credentials: Pick<BedrockReplayCredentials, "AWS_ACCESS_KEY_ID" | "AWS_SECRET_ACCESS_KEY"> & { AWS_SESSION_TOKEN?: string }, region = bedrockRegion) {
  if (request.headers.host !== `bedrock-runtime.${region}.amazonaws.com` || request.method !== "POST" || !request.url) {
    throw new Error("Bedrock replay expected a POST to its regional host");
  }
  const authorization = request.headers.authorization ?? "";
  const date = request.headers["x-amz-date"];
  const signing = /^AWS4-HMAC-SHA256 Credential=([^/]+)\/(\d{8})\/([^/]+)\/bedrock\/aws4_request, SignedHeaders=([^,]+), Signature=[0-9a-f]{64}$/.exec(authorization);
  const signedHeaders = signing?.[4].split(";") ?? [];
  if (!signing || signing[1] !== credentials.AWS_ACCESS_KEY_ID || signing[3] !== region ||
      request.headers["x-amz-security-token"] !== credentials.AWS_SESSION_TOKEN ||
      typeof date !== "string" || !/^\d{8}T\d{6}Z$/.test(date) || !date.startsWith(signing[2]) ||
      signedHeaders.some((header, i) => i > 0 && header <= signedHeaders[i - 1]) ||
      !["host", "x-amz-date", ...(credentials.AWS_SESSION_TOKEN ? ["x-amz-security-token"] : [])].every(header => signedHeaders.includes(header)) ||
      !verifiesConverseSignature({ path: request.url, headers: request.headers, bodyBytes }, credentials.AWS_SECRET_ACCESS_KEY, region)) {
    throw new Error("Bedrock replay expected scoped SigV4 with the fixture session credentials");
  }
}

export function startNativeReplayProxy(host: string, routes: { openai?: string; bedrock?: string }) {
  return startNativeProviderProxy({
    ...(routes.openai ? { [openAIAuthority]: routes.openai } : {}),
    ...(routes.bedrock ? { [bedrockAuthority]: routes.bedrock } : {}),
  }, { host });
}
