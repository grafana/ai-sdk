import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";

export interface OfficialProtocol {
  name: string;
  provider: string;
  origin: string;
  path: string;
  credential: "authorization" | "x-api-key";
  terminal: "done" | "message_stop";
  sdkBasePath?: string;
  requestHeaders?: Readonly<Record<string, string>>;
}

export const openAIChat: OfficialProtocol = {
  name: "openai-chat",
  provider: "openai-compatible",
  origin: "https://api.openai.com",
  path: "/v1/chat/completions",
  credential: "authorization",
  terminal: "done",
};

export const anthropicMessages = {
  name: "anthropic-messages",
  provider: "anthropic",
  origin: "https://api.anthropic.com",
  path: "/v1/messages",
  credential: "x-api-key",
  terminal: "message_stop",
  sdkBasePath: "/",
  requestHeaders: { "anthropic-version": "2023-06-01" },
} satisfies OfficialProtocol;

export const profile = openAIChat.name;
export const acquisitionRequestFile = "recorded-requests.jsonl";
export const acquisitionSDKFile = "recorded-sdk.json";
export const acquisitionMetadataFile = "recording.json";
export const acquisitionFiles = [acquisitionRequestFile, acquisitionSDKFile, acquisitionMetadataFile];

export function officialProfile(env = process.env) {
  const name = env.CONFORMANCE_PROFILE;
  if (name === undefined) return false;
  assert.ok(name === profile || name === anthropicMessages.name, "unsupported conformance profile");
  return true;
}

export function officialProfileRoot(root: string) {
  return join(root, "testdata", "inbound");
}

export function digest(bytes: Buffer) {
  return createHash("sha256").update(bytes).digest("hex");
}

export function readAcquisition(dir: string, version: string, inputFiles: readonly string[] = ["input.chunks.txt"],
  identity: { protocol: OfficialProtocol; client: string; headersForConfig?: (bytes: Buffer) => OfficialProtocol["requestHeaders"] } =
    { protocol: openAIChat, client: "openai-node" }) {
  const read = (name: string) => {
    const path = join(dir, name);
    assert.ok(lstatSync(path).isFile(), `not a regular acquisition file: ${name}`);
    return readFileSync(path);
  };
  const metadata = read(acquisitionMetadataFile);
  const record = JSON.parse(metadata.toString("utf8"));
  assert.equal(record.profile, identity.protocol.name, "wrong acquisition profile");
  assert.equal(record.source, "live", "expected a live acquisition");
  assert.equal(record.origin, identity.protocol.origin, "unexpected acquisition origin");
  assert.deepEqual(record.client, { name: identity.client, version }, "acquisition SDK pin differs from the reference");
  const names = ["config.yaml", ...inputFiles, acquisitionRequestFile, acquisitionSDKFile];
  const bytes = Object.fromEntries(names.map(name => [name, read(name)]));
  const inputs = Object.fromEntries(names.map(name => [name, digest(bytes[name])]));
  assert.deepEqual(record.inputs, inputs, "live acquisition inputs did not match their provenance");
  const headers = identity.headersForConfig ? identity.headersForConfig(bytes["config.yaml"]) : identity.protocol.requestHeaders;
  assert.deepEqual(record.protocolHeaders, headers, "unexpected acquisition protocol headers");
  return { bytes, inputs: { ...inputs, [acquisitionMetadataFile]: digest(metadata) }, model: record.model,
    observedSDK: JSON.parse(bytes[acquisitionSDKFile].toString("utf8")) as unknown };
}
