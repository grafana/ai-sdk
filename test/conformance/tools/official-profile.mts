import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";

export const profile = "openai-chat";
export const acquisitionRequestFile = "recorded-requests.jsonl";
export const acquisitionSDKFile = "recorded-sdk.json";
export const acquisitionMetadataFile = "recording.json";
export const acquisitionFiles = ["input.sse", acquisitionRequestFile, acquisitionSDKFile, acquisitionMetadataFile];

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

export function readAcquisition(dir: string, version: string, input: string) {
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
  const names = ["config.yaml", input, acquisitionRequestFile, acquisitionSDKFile];
  const bytes = Object.fromEntries(names.map(name => [name, read(name)]));
  const inputs = Object.fromEntries(names.map(name => [name, digest(bytes[name])]));
  assert.deepEqual(record.inputs, inputs, "live acquisition inputs did not match their provenance");
  return { bytes, inputs: { ...inputs, [acquisitionMetadataFile]: digest(metadata) }, model: record.model,
    observedSDK: JSON.parse(bytes[acquisitionSDKFile].toString("utf8")) as unknown };
}

export function officialStreamValues(body: Buffer): unknown[] {
  const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body);
  const blocks = text.split(/\r?\n\r?\n/);
  if (/\r(?!\n)|(?:^|\n)\uFEFF/.test(text) || blocks.pop() !== "") throw new Error("unsupported Chat SSE framing");
  const data = blocks.flatMap(block => {
    const fields = block.split(/\r?\n/).filter(line => line === "data" || line.startsWith("data:"));
    if (!fields.length) return [];
    if (fields.length !== 1 || !fields[0].startsWith("data: ")) throw new Error("unsupported Chat SSE data event");
    return [fields[0].slice(6)];
  });
  if (data.length < 2 || data.at(-1) !== "[DONE]" || data.indexOf("[DONE]") !== data.length - 1) {
    throw new Error("expected one terminal Chat SSE sentinel");
  }
  return data.slice(0, -1).map(line => {
    const value: unknown = JSON.parse(line);
    assert.ok(value && typeof value === "object" && !Array.isArray(value), "expected Chat SSE object");
    return value;
  });
}
