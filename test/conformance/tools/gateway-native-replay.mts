import { randomBytes } from "node:crypto";
import type { IncomingMessage } from "node:http";
import { nativeProxyCertificate, startNativeProviderProxy } from "../../../ai-gateway/test/providerwire-v4/native-provider-proxy.ts";
import { verifiesConverseSignature } from "../../../ai-gateway/test/providerwire-v4/native-bedrock.ts";
import { bedrockAuthority, bedrockRegion, containerHost, openAIAuthority } from "./gateway-runtime.mts";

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

export function checkBedrockRequest(request: Pick<IncomingMessage, "headers" | "method" | "url">, bodyBytes: Buffer, credentials: ReturnType<typeof bedrockReplayCredentials>) {
  if (request.headers.host !== bedrockAuthority.replace(":443", "") || request.method !== "POST" || !request.url) {
    throw new Error("Bedrock replay expected a POST to its regional host");
  }
  const authorization = request.headers.authorization ?? "";
  const date = request.headers["x-amz-date"];
  const signing = /^AWS4-HMAC-SHA256 Credential=([^/]+)\/(\d{8})\/([^/]+)\/bedrock\/aws4_request, SignedHeaders=([^,]+), Signature=[0-9a-f]{64}$/.exec(authorization);
  const signedHeaders = signing?.[4].split(";") ?? [];
  if (!signing || signing[1] !== credentials.AWS_ACCESS_KEY_ID || signing[3] !== bedrockRegion ||
      request.headers["x-amz-security-token"] !== credentials.AWS_SESSION_TOKEN ||
      typeof date !== "string" || !/^\d{8}T\d{6}Z$/.test(date) || !date.startsWith(signing[2]) ||
      signedHeaders.some((header, i) => i > 0 && header <= signedHeaders[i - 1]) ||
      !["host", "x-amz-date", "x-amz-security-token"].every(header => signedHeaders.includes(header)) ||
      !verifiesConverseSignature({ path: request.url, headers: request.headers, bodyBytes }, credentials.AWS_SECRET_ACCESS_KEY)) {
    throw new Error("Bedrock replay expected scoped SigV4 with the fixture session credentials");
  }
}

export async function startNativeReplayProxy(host: string, routes: { openai?: string; bedrock?: string }, bedrockEnv: ReturnType<typeof bedrockReplayCredentials>) {
  const proxy = await startNativeProviderProxy({
    ...(routes.openai ? { [openAIAuthority]: routes.openai } : {}),
    ...(routes.bedrock ? { [bedrockAuthority]: routes.bedrock } : {}),
  }, { host });
  return {
    proxy: `http://${containerHost}:${new URL(proxy.url).port}`,
    ca: nativeProxyCertificate,
    env: routes.bedrock ? bedrockEnv : {},
    close: proxy.stop,
  };
}
