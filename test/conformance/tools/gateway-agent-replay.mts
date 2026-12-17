import { isDeepStrictEqual, parseArgs } from "node:util";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { z } from "zod";
import { nativeProxyEnvironment } from "../../../ai-gateway/test/providerwire-v4/native-provider-proxy.ts";
import { startNativeReplayProxy } from "./gateway-native-replay.mts";
import { check, screenPublic } from "./inbound-record-case.mts";
import { readBytes, responseLimit, screenHTTPBody, send } from "./inbound-record-transport.mts";
import { agentRoute } from "./gateway-agent-recording.mts";
import { agents, maxRequestBytes, maxRequests, openRouterHost, type Agent } from "./gateway-agent-profiles.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { requestSnapshotForComparison } from "./common.mts";
import { replayAdapter, replayRequestErrors, startReplayServer } from "./replay.mts";
import { replayHeaderAllowed } from "./replay-response.mts";

const token = z.string().regex(/^[\w][\w.:/-]{0,127}$/);
const sha = z.string().regex(/^[a-f0-9]{64}$/);
const headers = z.record(z.string(), z.string());
const manifest = z.strictObject({
  agent: z.enum(["claude", "pi", "opencode", "codex"]), version: z.string(), source: z.string(), api: z.enum(["messages", "chat", "responses"]),
  model: token, small: z.union([token, z.literal("")]), artifact: z.strictObject({ platform: z.literal("linux/arm64"), sha256: sha }),
  recorderRevision: z.string().regex(/^[a-f0-9]{40}$/), planSHA256: sha.optional(), codexSandboxMode: z.literal("danger-full-access").optional(),
  observation: z.strictObject({ exit: z.int().nullable(), marker: z.boolean(), requests: z.int().min(1).max(maxRequests) }),
  inputs: z.array(z.string()).min(1).max(maxRequests), http: z.array(z.strictObject({ status: z.int().min(200).max(599), headers, outputTokenCap: z.int().positive().nullable().optional() })),
});
const requestShape = z.strictObject({ method: z.enum(["POST", "HEAD", "GET"]), path: z.string(), headers, body: z.string() });
const enrollment = z.array(z.strictObject({ name: z.string().regex(/^[a-z0-9-]+$/), exchange: z.int().positive(),
  expectedFailure: z.strictObject({ issues: z.array(z.int().positive()).min(1), differences: z.array(z.string()).min(1) }).optional() })).min(1);

const providers = { messages: "anthropic", chat: "openai-compatible", responses: "openai" } as const;

export function loadAgentCapture(directory: string) {
  const metadata = manifest.parse(JSON.parse(readFileSync(join(directory, "agent.json"), "utf8")));
  const profile = agents[metadata.agent];
  assertAgentSource(metadata.agent, metadata.source, metadata.api);
  check(metadata.version === profile.version, "agent capture does not match the pinned client version");
  const requests = readFileSync(join(directory, "requests.jsonl"), "utf8").trimEnd().split("\n").map(line => requestShape.parse(JSON.parse(line)));
  check(requests.length === metadata.observation.requests && requests.length === metadata.inputs.length && requests.length === metadata.http.length,
    "agent capture exchange counts differ");
  screenPublic({ metadata, requests });
  const exchanges = requests.map((request, index) => {
    const filename = metadata.inputs[index];
    const framing = z.enum(["empty", "json", "sse"]).parse(filename.split(".").at(-1));
    check(filename === `input-${index + 1}.${framing}` && agentRoute(metadata.api, request.method, request.path), "invalid agent replay input or request route");
    const bytes = readFileSync(join(directory, filename));
    check(bytes.length <= responseLimit, "agent replay response exceeds its limit");
    const http = metadata.http[index];
    check(Object.keys(http.headers).every(replayHeaderAllowed), "agent capture response headers are not allowlisted");
    screenHTTPBody(metadata.api, framing, http.status, bytes, false, new Set(), false);
    check(Buffer.byteLength(request.body) <= maxRequestBytes, "agent replay request exceeds its limit");
    if (request.method === "POST") {
      const model: unknown = JSON.parse(request.body).model;
      check(model === metadata.model || metadata.small && model === metadata.small, "agent replay request has an undeclared model");
    } else check(request.body === "", "agent replay bodyless request has a payload");
    return { request, http, framing, bytes };
  });
  return { metadata, exchanges, provider: providers[metadata.api] };
}

function assertAgentSource(agent: Agent, source: string, api: string) {
  check(api === agents[agent].api && (source === agents[agent].host || api === "chat" && source === openRouterHost),
    "agent capture does not match the pinned native reference");
}

export function loadAgentEnrollment(directory: string) {
  const capture = loadAgentCapture(directory);
  const cases = enrollment.parse(JSON.parse(readFileSync(join(directory, "replay.json"), "utf8")));
  check(cases.length === capture.exchanges.length && new Set(cases.map(c => c.name)).size === cases.length &&
    cases.every((c, i) => c.exchange === i + 1), "agent enrollment must name every captured exchange in order");
  return { capture, cases };
}

type Exchange = ReturnType<typeof loadAgentCapture>["exchanges"][number];

function streamData(body: Buffer) {
  return body.toString("utf8").replace(/\r\n?/g, "\n").split("\n\n").flatMap(frame => {
    const data = frame.split("\n").filter(line => /^data(?::|$)/.test(line)).map(line => line.slice(5).trimStart()).join("\n");
    return data && data !== "[DONE]" ? [JSON.parse(data)] : [];
  });
}

export function agentResponseProjection(api: string, body: Buffer, framing: Exchange["framing"], status: number) {
  if (framing === "empty") return null;
  if (framing === "json") {
    const value = JSON.parse(body.toString("utf8"));
    return status >= 400 ? { type: value.error?.type ?? value.type, code: value.error?.code ?? value.code } : value;
  }
  const values = streamData(body);
  if (api === "responses") {
    const final = values.at(-1);
    return { type: final?.type, status: final?.response?.status, output: final?.response?.output, usage: final?.response?.usage };
  }
  if (api === "chat") {
    const toolCalls = new Map<number, { id?: string; name: string; arguments: string }>();
    let text = "", reasoning = "";
    const reasoningDetails: unknown[] = [];
    let finish: string | undefined;
    let usage: unknown;
    for (const value of values) {
      if (value.usage) usage = value.usage;
      for (const { delta, finish_reason } of value.choices ?? []) {
        finish = finish_reason ?? finish;
        text += delta?.content ?? "";
        reasoning += delta?.reasoning_content ?? delta?.reasoning ?? "";
        if (Array.isArray(delta?.reasoning_details)) reasoningDetails.push(...delta.reasoning_details);
        for (const tool of delta?.tool_calls ?? []) {
          const current = toolCalls.get(tool.index) ?? { name: "", arguments: "" };
          if (tool.id) current.id = tool.id;
          current.name += tool.function?.name ?? "";
          current.arguments += tool.function?.arguments ?? "";
          toolCalls.set(tool.index, current);
        }
      }
    }
    return { text, reasoning, ...(reasoningDetails.length ? { reasoningDetails } : {}),
      tools: [...toolCalls.values()].map(tool => ({ ...tool, arguments: JSON.parse(tool.arguments || "{}") })), finish, usage: comparableUsage(usage) };
  }
  const blocks = new Map<number, Record<string, unknown>>();
  const fragments = new Map<number, string>();
  let stop: unknown;
  let usage = {};
  for (const value of values) {
    if (value.type === "message_start") usage = { ...usage, ...value.message.usage };
    if (value.type === "message_delta") {
      usage = { ...usage, ...value.usage };
      stop = Object.fromEntries(Object.entries(value.delta).filter(([, item]) => item !== null));
    }
    if (value.type === "content_block_start") blocks.set(value.index, value.content_block);
    const block = blocks.get(value.index);
    if (value.type === "content_block_delta" && block) {
      const delta = value.delta;
      for (const key of ["text", "thinking", "signature"]) if (typeof delta[key] === "string") block[key] = String(block[key] ?? "") + delta[key];
      if (typeof delta.partial_json === "string") fragments.set(value.index, (fragments.get(value.index) ?? "") + delta.partial_json);
    }
  }
  for (const [index, json] of fragments) if (json) blocks.get(index)!.input = JSON.parse(json);
  return { blocks: [...blocks.values()], stop, usage: comparableUsage(usage) };
}

function comparableUsage(usage: unknown): unknown {
  if (!usage || typeof usage !== "object") return usage;
  return Object.fromEntries(Object.entries(usage).flatMap(([key, value]) => {
    if (["cost", "cost_details", "is_byok"].includes(key)) return [[key, value]];
    if (value === null || value === 0 && !["input_tokens", "output_tokens", "prompt_tokens", "completion_tokens", "total_tokens"].includes(key)) return [];
    const comparable = comparableUsage(value);
    return comparable && typeof comparable === "object" && !Object.keys(comparable).length ? [] : [[key, comparable]];
  }));
}

function comparableNativeRequest(api: string, body: string) {
  const request = JSON.parse(body);
  if (api === "messages") {
    delete request.metadata;
    return requestSnapshotForComparison("anthropic", { method: "POST", path: "/v1/messages", headers: {}, body: request }).body;
  }
  if (api !== "chat") return request;
  if (request.store === undefined) request.store = false;
  if (request.tools?.length && request.tool_choice === undefined) request.tool_choice = "auto";
  for (const tool of request.tools ?? []) if (tool.function?.strict === false) delete tool.function.strict;
  for (const message of request.messages ?? []) {
    if (Array.isArray(message.content) && message.content.length === 1) {
      const [part] = message.content;
      if (part.type === "text" && Object.keys(part).length === 2) message.content = part.text;
    }
  }
  return request;
}

function differencePaths(expected: unknown, actual: unknown, path: string, depth = 0): string[] {
  if (isDeepStrictEqual(expected, actual)) return [];
  if (depth >= 8 || !expected || !actual || typeof expected !== "object" || typeof actual !== "object" ||
      Array.isArray(expected) !== Array.isArray(actual)) return [path];
  const left = expected as Record<string, unknown>;
  const right = actual as Record<string, unknown>;
  return [...new Set([...Object.keys(left), ...Object.keys(right)])].sort().flatMap(key => differencePaths(left[key], right[key], `${path}.${key}`, depth + 1));
}

export async function replayAgentCapture(capture: ReturnType<typeof loadAgentCapture>, binaries: string, gateway: string, signal: AbortSignal,
  invoked: () => void, protect: (key: string) => void = () => {}) {
  const { metadata, exchanges, provider } = capture;
  const key = `backend-${randomUUID()}`;
  const token = `glsa_${randomUUID()}`;
  protect(key);
  protect(token);
  const expectedNativePath = metadata.api === "responses" ? "/v1/responses" : metadata.api === "chat" ? "/v1/chat/completions" : "/v1/messages";
  const replay = await startReplayServer(provider, undefined, request => {
    check(request.url?.split("?", 1)[0] === expectedNativePath && request.method === "POST", "agent replay used an unexpected native endpoint");
    check(provider === "anthropic" ? request.headers["x-api-key"] === key && !request.headers.authorization :
      request.headers.authorization === `Bearer ${key}` && !request.headers["x-api-key"], "agent replay used an unexpected native credential");
  });
  let proxy: Awaited<ReturnType<typeof startNativeReplayProxy>> | undefined;
  try {
    if (provider === "openai") proxy = await startNativeReplayProxy("127.0.0.1", { openai: replay.url });
    const baseURL = replay.url + replayAdapter(provider).basePath;
    const models = Object.fromEntries([...new Set([metadata.model, metadata.small].filter(Boolean))].map((model, i) =>
      [`conformance-${i}`, { name: model, aliases: [model], primary: { provider: "replay", model } }]));
    const env = proxy ? nativeProxyEnvironment(proxy.url) : { GF_PLUGIN_CUSTOM_ENDPOINTS: baseURL };
    const host = await startPlatformHost({ binaries, gateway, catalog: "", token, key, signal, env });
    try {
      const url = new URL(host.namespaceURL);
      const base = `${url.pathname}/modelcatalogs/conformance`;
      const saved = await fetch(`${host.namespaceURL}/modelcatalogs`, { method: "POST", signal, redirect: "error",
        headers: { authorization: `Bearer ${token}`, "content-type": "application/json" },
        body: JSON.stringify({ apiVersion: "aigateway.ext.grafana.app/v1alpha1", kind: "ModelCatalog", metadata: { name: "conformance" },
          spec: { providers: { replay: { type: provider, ...(!proxy ? { baseURL } : {}), ...(provider === "openai-compatible" ? { useMaxCompletionTokens: true } : {}) } }, models },
          secure: { replay: { create: key } } }) });
      await saved.body?.cancel();
      check(saved.status === 201, `could not save the replay ModelCatalog (HTTP ${saved.status})`);
      const results = [];
      for (const [index, exchange] of exchanges.entries()) {
        const { request, http, bytes, framing } = exchange;
        const inference = request.method === "POST" && !request.path.includes("/count_tokens");
        const session = replay.activate(`${metadata.agent}/${index + 1}`, { responses: inference ? [bytes] : [], unary: framing !== "sse", http: inference ? [http] : [] });
        let result;
        try {
          const payload = Buffer.from(request.body);
          invoked();
          const response = await send(url, base + request.path, { ...request.headers, authorization: `Bearer ${token}`,
            ...(request.method === "POST" ? { "content-length": String(payload.length) } : {}) }, payload,
          AbortSignal.any([signal, AbortSignal.timeout(15_000)]), request.method);
          const data = await readBytes(response, responseLimit);
          const status = response.statusCode ?? 0;
          const differences: string[] = [];
          if (status !== http.status) differences.push(`status:${http.status}->${status}`);
          else if (request.method === "GET" && status === 200) {
            const includesModel = (body: Buffer) => {
              const value = JSON.parse(body.toString("utf8"));
              return typeof value.has_more === "boolean" && Array.isArray(value.data) && value.data.some((item: { id: string }) => item.id === metadata.model);
            };
            check(includesModel(bytes), "recorded discovery did not list the approved model");
            if (!includesModel(data)) differences.push("discovery.models");
          } else {
            const observedFraming = request.method === "HEAD" ? "empty" : response.headers["content-type"]?.startsWith("text/event-stream") ? "sse" : "json";
            if (observedFraming !== framing) differences.push(`framing:${framing}->${observedFraming}`);
            else {
              screenHTTPBody(metadata.api, framing, status, data, false, new Set([key, token]), false);
              const expected = agentResponseProjection(metadata.api, bytes, framing, status);
              const observed = agentResponseProjection(metadata.api, data, framing, status);
              differences.push(...differencePaths(expected, observed, "response"));
            }
          }
          const count = session.requestCount;
          if (count !== Number(inference)) differences.push(`native-count:${Number(inference)}->${count}`);
          if (count === 1 && session.requests.length === 1 && inference) {
            const actual = session.requests[0];
            const expected = comparableNativeRequest(metadata.api, request.body);
            const observed = comparableNativeRequest(metadata.api, actual.bodyJSON);
            differences.push(...differencePaths(expected, observed, "native-request"));
            if (request.headers["anthropic-version"] !== actual.headers["anthropic-version"]) differences.push("native-headers.anthropic-version");
          }
          result = { exchange: index + 1, status, count, differences, replayErrors: [] as string[] };
        } finally { replay.deactivate(); }
        const errors = replayRequestErrors(session);
        result.replayErrors = result.count === 0 && inference && errors.length === 1 && errors[0].includes("replay consumed 0 of 1 inputs") ? [] : errors;
        results.push(result);
      }
      return results;
    } finally { await host.close(); }
  } finally {
    try { await proxy?.stop(); }
    finally { await replay.close(); }
    check(!replay.stray.length, "agent replay received stray native requests");
  }
}

export function checkAgentReplay(cases: z.infer<typeof enrollment>, replay: Awaited<ReturnType<typeof replayAgentCapture>>) {
  if (cases.length !== replay.length) return ["agent replay exchange count differs from enrollment"];
  return cases.flatMap((c, i) => {
    const actual = replay[i];
    const pinned = c.expectedFailure?.differences ?? [];
    if (!actual || actual.replayErrors.length || !isDeepStrictEqual(actual.differences, pinned)) return [`${c.name}: expected ${pinned.join(", ") || "no differences"}, observed ${actual?.differences.join(", ") || "no differences"}${actual?.replayErrors.length ? "; replay integrity failed" : ""}`];
    return [];
  });
}

if (process.argv[1] === import.meta.filename) {
  const { values } = parseArgs({ options: { capture: { type: "string" }, "bin-dir": { type: "string" } } });
  check(values.capture && values["bin-dir"], "supply --capture and --bin-dir");
  const existing = loadAgentCapture(resolve(values.capture));
  const results = await replayAgentCapture(existing, resolve(values["bin-dir"]), resolve(import.meta.dirname, "../../../ai-gateway"), AbortSignal.timeout(60_000), () => {});
  console.log(JSON.stringify(results, null, 2));
}
