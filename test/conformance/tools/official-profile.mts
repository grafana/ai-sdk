import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { isDeepStrictEqual } from "node:util";

export interface OfficialProtocol {
  name: string;
  provider: string;
  origin: string;
  path: string;
  credential: "authorization" | "x-api-key";
  terminal: "done" | "message_stop" | "response.incomplete" | "response.completed";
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

export const openAIResponses = Object.freeze({
  name: "openai-responses",
  provider: "openai",
  origin: "https://api.openai.com",
  path: "/v1/responses",
  credential: "authorization",
  terminal: "response.incomplete",
} satisfies OfficialProtocol);

export const openAICompletedResponses = Object.freeze({
  ...openAIResponses,
  terminal: "response.completed",
} satisfies OfficialProtocol);

export function isResponsesSelector(value: string | null | undefined) {
  return typeof value === "string" && /^(?:openai\/recorded\/)?responses-/.test(value);
}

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

export function officialClientPin(dependency: string): string {
  return JSON.parse(readFileSync(new URL("./package.json", import.meta.url), "utf8")).dependencies[dependency];
}

export function digest(bytes: Buffer) {
  return createHash("sha256").update(bytes).digest("hex");
}

export const officialResponseLimit = 128 * 1024;

const jsonTokens = /("(?:[^"\\\u0000-\u001f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*")([ \t\r\n]*:)?|[{}\[\]]/g;

export function* jsonStringValues(raw: string) {
  for (const [, quoted] of raw.matchAll(jsonTokens)) {
    if (quoted) yield JSON.parse(quoted) as string;
  }
}

function checkUniqueJSONMembers(raw: string) {
  const containers: (Set<string> | undefined)[] = [];
  for (const [token, quoted, member] of raw.matchAll(jsonTokens)) {
    if (member) {
      const keys = containers.at(-1);
      const key = JSON.parse(quoted) as string;
      assert.ok(keys && !keys.has(key), "duplicate member in completed Responses SSE payload");
      keys.add(key);
    } else if (token === "{") containers.push(new Set());
    else if (token === "[") containers.push(undefined);
    else if (token === "}" || token === "]") containers.pop();
  }
}

export function officialStreamValues(body: Buffer, terminal: OfficialProtocol["terminal"] = "done"): unknown[] {
  if (body.length > officialResponseLimit) throw new Error("official SSE response exceeded the capture limit");
  const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body);
  const blocks = text.split(/\r?\n\r?\n/);
  const dialect = terminal === "done" ? "Chat" : terminal === "message_stop" ? "Messages" : "Responses";
  if (/\r(?!\n)|(?:^|\n)\uFEFF/.test(text) || blocks.pop() !== "") throw new Error(`unsupported ${dialect} SSE framing`);
  const namedEvents: string[] = [];
  const data = blocks.flatMap(block => {
    const lines = block.split(/\r?\n/);
    const fields = lines.filter(line => line === "data" || line.startsWith("data:"));
    const names = lines.filter(line => line === "event" || line.startsWith("event:"));
    if (!fields.length) {
      if (dialect === "Responses" && names.length) throw new Error("Responses SSE event has no data");
      return [];
    }
    if (fields.length !== 1 || !fields[0].startsWith("data: ")) throw new Error(`unsupported ${dialect} SSE data event`);
    if (terminal !== "done") {
      const name = names[0]?.slice(6).replace(/^ /, "");
      if (names.length !== 1 || !name) throw new Error(`expected one named ${dialect} SSE event`);
      namedEvents.push(name);
    }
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
  const values: unknown[] = data.map((line, index) => {
    const value: unknown = JSON.parse(line);
    if (terminal === "response.completed") checkUniqueJSONMembers(line);
    if (!value || typeof value !== "object" || !("type" in value) || value.type !== namedEvents[index]) {
      throw new Error(`${dialect} SSE event name differs from its payload type`);
    }
    return value;
  });
  const isTerminal = (value: unknown) => value && typeof value === "object" && "type" in value && value.type === terminal;
  if (values.length < 2 || !isTerminal(values.at(-1)) || values.findIndex(isTerminal) !== values.length - 1) {
    throw new Error("expected one terminal SSE event");
  }
  return values;
}

export function officialUnaryValue(body: Buffer, terminal: OfficialProtocol["terminal"] = "done"): unknown {
  if (terminal === "response.incomplete" || terminal === "response.completed") throw new Error("official Responses acquisition is stream-only");
  if (body.length > officialResponseLimit) throw new Error("official unary response exceeded the capture limit");
  const value = JSON.parse(new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body));
  if (terminal === "message_stop") {
    if (value?.type !== "message" || value.role !== "assistant" || typeof value.id !== "string" || !value.id || !Array.isArray(value.content)) {
      throw new Error("not a complete native unary Messages response");
    }
    return value;
  }
  if ((value?.object !== undefined && value.object !== "chat.completion") ||
      !Array.isArray(value?.choices) || !value.choices.length || value.choices.some((choice: { message?: unknown }) =>
        !choice?.message || typeof choice.message !== "object" || Array.isArray(choice.message))) {
    throw new Error("not a complete native unary Chat completion");
  }
  return value;
}

export function readAcquisition(dir: string, version: string, inputFiles: readonly string[],
  identity: { protocol: OfficialProtocol; client: string; headersForConfig?: (bytes: Buffer) => OfficialProtocol["requestHeaders"];
    fileLimits?: Readonly<Record<string, number>> } =
    { protocol: openAIChat, client: "openai-node" }) {
  const read = (name: string) => {
    const path = join(dir, name);
    const stat = lstatSync(path);
    assert.ok(stat.isFile(), `not a regular acquisition file: ${name}`);
    const limit = identity.fileLimits?.[name];
    assert.ok(limit === undefined || stat.size <= limit, `acquisition file exceeded its byte limit: ${name}`);
    return readFileSync(path);
  };
  const parse = (bytes: Buffer, name: string) => {
    try { return JSON.parse(bytes.toString("utf8")); }
    catch { throw new Error(`invalid acquisition JSON: ${name}`); }
  };
  const metadata = read(acquisitionMetadataFile);
  const record = parse(metadata, acquisitionMetadataFile);
  assert.ok(record?.profile === identity.protocol.name, "wrong acquisition profile");
  assert.ok(record.source === "live", "expected a live acquisition");
  assert.ok(record.origin === identity.protocol.origin, "unexpected acquisition origin");
  assert.ok(isDeepStrictEqual(record.client, { name: identity.client, version }), "acquisition SDK pin differs from the reference");
  const names = ["config.yaml", ...inputFiles, acquisitionRequestFile, acquisitionSDKFile];
  const bytes = Object.fromEntries(names.map(name => [name, read(name)]));
  const inputs = Object.fromEntries(names.map(name => [name, digest(bytes[name])]));
  assert.ok(isDeepStrictEqual(record.inputs, inputs), "live acquisition inputs did not match their provenance");
  const headers = identity.headersForConfig ? identity.headersForConfig(bytes["config.yaml"]) : identity.protocol.requestHeaders;
  assert.ok(isDeepStrictEqual(record.protocolHeaders, headers), "unexpected acquisition protocol headers");
  return { bytes, inputs: { ...inputs, [acquisitionMetadataFile]: digest(metadata) }, model: record.model,
    observedSDK: parse(bytes[acquisitionSDKFile], acquisitionSDKFile) as unknown };
}
