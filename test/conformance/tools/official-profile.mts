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

export const profile = openAIChat.name;
export const acquisitionRequestFile = "recorded-requests.jsonl";
export const acquisitionSDKFile = "recorded-sdk.json";
export const acquisitionMetadataFile = "recording.json";
export const acquisitionFiles = [acquisitionRequestFile, acquisitionSDKFile, acquisitionMetadataFile];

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

export const officialResponseLimit = 128 * 1024;

export function officialStreamValues(body: Buffer, terminal: OfficialProtocol["terminal"] = "done"): unknown[] {
  if (body.length > officialResponseLimit) throw new Error("official SSE response exceeded the capture limit");
  const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body);
  const blocks = text.split(/\r?\n\r?\n/);
  if (/\r(?!\n)|(?:^|\n)\uFEFF/.test(text) || blocks.pop() !== "") throw new Error("unsupported Chat SSE framing");
  const data = blocks.flatMap(block => {
    const fields = block.split(/\r?\n/).filter(line => line === "data" || line.startsWith("data:"));
    if (!fields.length) return [];
    if (fields.length !== 1 || !fields[0].startsWith("data: ")) throw new Error("unsupported Chat SSE data event");
    return [fields[0].slice(6)];
  });
  if (terminal === "done") {
    if (data.length < 2 || data.at(-1) !== "[DONE]" || data.indexOf("[DONE]") !== data.length - 1) {
      throw new Error("expected one literal terminal Chat SSE sentinel");
    }
    return data.slice(0, -1).map(line => {
      const value: unknown = JSON.parse(line);
      if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("expected Chat SSE object");
      return value;
    });
  }
  const values: unknown[] = data.map(line => JSON.parse(line));
  const isTerminal = (value: unknown) => value && typeof value === "object" && "type" in value && value.type === terminal;
  if (values.length < 2 || !isTerminal(values.at(-1)) || values.findIndex(isTerminal) !== values.length - 1) {
    throw new Error("expected one terminal SSE event");
  }
  return values;
}

export function officialUnaryValue(body: Buffer): unknown {
  if (body.length > officialResponseLimit) throw new Error("official unary response exceeded the capture limit");
  const value = JSON.parse(new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body));
  if ((value?.object !== undefined && value.object !== "chat.completion") ||
      !Array.isArray(value?.choices) || !value.choices.length || value.choices.some((choice: { message?: unknown }) =>
        !choice?.message || typeof choice.message !== "object" || Array.isArray(choice.message))) {
    throw new Error("not a complete native unary Chat completion");
  }
  return value;
}

export function readAcquisition(dir: string, version: string, inputFiles: readonly string[]) {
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
  const names = ["config.yaml", ...inputFiles, acquisitionRequestFile, acquisitionSDKFile];
  const bytes = Object.fromEntries(names.map(name => [name, read(name)]));
  const inputs = Object.fromEntries(names.map(name => [name, digest(bytes[name])]));
  assert.deepEqual(record.inputs, inputs, "live acquisition inputs did not match their provenance");
  return { bytes, inputs: { ...inputs, [acquisitionMetadataFile]: digest(metadata) }, model: record.model,
    observedSDK: JSON.parse(bytes[acquisitionSDKFile].toString("utf8")) as unknown };
}
