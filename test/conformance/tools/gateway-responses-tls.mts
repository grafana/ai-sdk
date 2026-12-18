import { readFileSync } from "node:fs";
import { join } from "node:path";
import { Agent } from "undici";
import { command } from "./gateway-command.mts";

export async function prepareResponsesReplayTLS(directory: string, signal?: AbortSignal) {
  const certificate = join(directory, "responses-replay-cert.pem");
  const keyFile = join(directory, "responses-replay-key.pem");
  await command("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=Gateway Responses loopback fixture",
    "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", keyFile, "-out", certificate], { signal });
  return { certificate, keyFile, cert: readFileSync(certificate), key: readFileSync(keyFile) };
}

export function responsesTLSAgent(ca: Buffer) {
  return new Agent({ connect: { ca, rejectUnauthorized: true } });
}
