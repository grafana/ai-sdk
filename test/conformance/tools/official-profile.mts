import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";

export const profile = "openai-chat";
export const acquisitionRequestFile = "recorded-requests.jsonl";
export const acquisitionSDKFile = "recorded-sdk.json";
export const acquisitionMetadataFile = "recording.json";
export const acquisitionFiles = ["input.chunks.txt", acquisitionRequestFile, acquisitionSDKFile, acquisitionMetadataFile];

export function officialProfile(env = process.env) {
  const name = env.CONFORMANCE_PROFILE;
  if (name === undefined) return false;
  assert.equal(name, profile, "unsupported conformance profile");
  return true;
}

export function officialProfileRoot(root: string) {
  return join(root, "testdata", "inbound");
}

export function digest(bytes: Buffer) {
  return createHash("sha256").update(bytes).digest("hex");
}

export function readAcquisition(dir: string, version: string) {
  const read = (name: string) => {
    const path = join(dir, name);
    assert.ok(lstatSync(path).isFile(), `not a regular acquisition file: ${name}`);
    return readFileSync(path);
  };
  const metadata = read(acquisitionMetadataFile);
  const record = JSON.parse(metadata.toString("utf8"));
  assert.equal(record.profile, profile, "wrong acquisition profile");
  assert.equal(record.source, "live", "expected a live acquisition");
  assert.equal(record.origin, "https://api.openai.com", "unexpected acquisition origin");
  assert.deepEqual(record.client, { name: "openai-node", version }, "acquisition SDK pin differs from the reference");
  const names = ["config.yaml", "input.chunks.txt", acquisitionRequestFile, acquisitionSDKFile];
  const bytes = Object.fromEntries(names.map(name => [name, read(name)]));
  const inputs = Object.fromEntries(names.map(name => [name, digest(bytes[name])]));
  assert.deepEqual(record.inputs, inputs, "live acquisition inputs did not match their provenance");
  return { bytes, inputs: { ...inputs, [acquisitionMetadataFile]: digest(metadata) }, model: record.model,
    observedSDK: JSON.parse(bytes[acquisitionSDKFile].toString("utf8")) as unknown };
}
