import { isDeepStrictEqual, parseArgs } from "node:util";
import { createHash, randomUUID } from "node:crypto";
import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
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
  checkoutRevision: z.string().regex(/^[a-f0-9]{40}$/), captureSourceSHA256: sha.optional(), planSHA256: sha.optional(), codexSandboxMode: z.literal("danger-full-access").optional(),
  observation: z.strictObject({ exit: z.int().nullable(), marker: z.boolean(), requests: z.int().min(1).max(maxRequests) }),
  inputs: z.array(z.string()).min(1).max(maxRequests), http: z.array(z.strictObject({ status: z.int().min(200).max(599), headers, outputTokenCap: z.int().nonnegative().nullable().optional() })),
});
const requestShape = z.strictObject({ method: z.enum(["POST", "HEAD", "GET"]), path: z.string(), headers, body: z.string() });
const controlShape = z.enum(["codex-default-tools", "chat-reasoning-history"]);
const enrollment = z.array(z.strictObject({ name: z.string().regex(/^[a-z0-9-]+$/), exchange: z.int().positive(),
  expectedFailure: z.strictObject({ issues: z.array(z.int().positive()).min(1), differences: z.array(z.string()).min(1),
    control: controlShape.optional() }).optional() })).min(1);

const providers = { messages: "anthropic", chat: "openai-compatible", responses: "openai" } as const;

function readCaptureFile(directory: string, name: string, limit: number) {
  const file = join(directory, name);
  const stat = lstatSync(file);
  check(stat.isFile() && stat.size <= limit, `invalid agent capture file: ${name}`);
  return readFileSync(file);
}

export function loadAgentCapture(directory: string) {
  const metadata = manifest.parse(JSON.parse(readCaptureFile(directory, "agent.json", 65_536).toString("utf8")));
  const profile = agents[metadata.agent];
  assertAgentSource(metadata.agent, metadata.source, metadata.api);
  check(metadata.version === profile.version, "agent capture does not match the pinned client version");
  const requests = readCaptureFile(directory, "requests.jsonl", 2 * maxRequestBytes * maxRequests).toString("utf8").trimEnd().split("\n")
    .map(line => requestShape.parse(JSON.parse(line)));
  check(requests.length === metadata.observation.requests && requests.length === metadata.inputs.length && requests.length === metadata.http.length,
    "agent capture exchange counts differ");
  screenPublic({ metadata, requests }, undefined, "publication");
  const exchanges = requests.map((request, index) => {
    const filename = metadata.inputs[index];
    const framing = z.enum(["empty", "json", "sse"]).parse(filename.split(".").at(-1));
    check(filename === `input-${index + 1}.${framing}` && agentRoute(metadata.api, request.method, request.path), "invalid agent replay input or request route");
    const bytes = readCaptureFile(directory, filename, responseLimit);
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
  const cases = enrollment.parse(JSON.parse(readCaptureFile(directory, "replay.json", 65_536).toString("utf8")));
  const expected = ["agent.json", "replay.json", "requests.jsonl", ...capture.metadata.inputs].sort();
  check(isDeepStrictEqual(readdirSync(directory).sort(), expected), "agent bundle contains unreferenced evidence");
  check(cases.length === capture.exchanges.length && new Set(cases.map(c => c.name)).size === cases.length &&
    cases.every((c, i) => c.exchange === i + 1), "agent enrollment must name every captured exchange in order");
  check(cases.every(c => !c.expectedFailure?.differences.includes("native-count:1->0") || c.expectedFailure.control),
    "a pre-native refusal enrollment requires an admission control");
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
    const reportedProviders: string[] = [];
    const toolCalls = new Map<number, { id?: string; type?: string; name: string; arguments: string }>();
    let role: string | undefined;
    let text = "", reasoning = "";
    const reasoningDetails: unknown[] = [];
    let finish: string | undefined;
    let usage: unknown;
    for (const value of values) {
      if (typeof value.provider === "string" && value.provider !== reportedProviders.at(-1)) reportedProviders.push(value.provider);
      if (value.usage) usage = value.usage;
      for (const { delta, finish_reason } of value.choices ?? []) {
        finish = finish_reason ?? finish;
        role = delta?.role ?? role;
        text += delta?.content ?? "";
        reasoning += delta?.reasoning_content ?? delta?.reasoning ?? "";
        if (Array.isArray(delta?.reasoning_details)) reasoningDetails.push(...delta.reasoning_details);
        for (const tool of delta?.tool_calls ?? []) {
          const current = toolCalls.get(tool.index) ?? { name: "", arguments: "" };
          if (tool.id) current.id = tool.id;
          if (tool.type) current.type = tool.type;
          current.name += tool.function?.name ?? "";
          current.arguments += tool.function?.arguments ?? "";
          toolCalls.set(tool.index, current);
        }
      }
    }
    return { role, text, reasoning, ...(reasoningDetails.length ? { reasoningDetails } : {}),
      ...(reportedProviders.length ? { providers: reportedProviders } : {}),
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

export function agentHTTPError(contentType: string | undefined, body: Buffer) {
  check(contentType?.split(";", 1)[0].trim() === "application/json", "agent replay expected a protocol JSON error");
  const error = z.object({ error: z.object({ type: z.string().regex(/^[a-z_]+$/), code: z.string().regex(/^[a-z_]+$/).optional(), message: z.string().min(1) }) })
    .parse(JSON.parse(body.toString("utf8"))).error;
  return `http-error:${error.type}/${error.code ?? "no-code"}`;
}

function admissionControl(request: Exchange["request"], kind: z.infer<typeof controlShape>) {
  const body = JSON.parse(request.body);
  if (kind === "chat-reasoning-history") {
    const fields = ["reasoning_content", "reasoning_details"];
    const assistants = body.messages.filter((message: { role: string }) => message.role === "assistant" && fields.some(field => Object.hasOwn(message, field)));
    check(assistants.length > 0, "admission control needs reasoning-bearing assistant history");
    for (const message of assistants) for (const field of fields) delete message[field];
  } else {
    const unsupported = ["namespace", "web_search"];
    check(unsupported.every(type => body.tools.some((tool: { type: string }) => tool.type === type)), "admission control needs both default Codex tool variants");
    body.tools = body.tools.filter((tool: { type: string }) => !unsupported.includes(tool.type));
  }
  return { ...request, body: JSON.stringify(body) };
}

function valueDigest(value: unknown) {
  return createHash("sha256").update(JSON.stringify(value, (_, item) => item && typeof item === "object" && !Array.isArray(item)
    ? Object.fromEntries(Object.keys(item).sort().map(key => [key, item[key]])) : item)).digest("hex").slice(0, 16);
}

export function differencePaths(expected: unknown, actual: unknown, path: string, depth = 0): string[] {
  if (isDeepStrictEqual(expected, actual)) return [];
  if (actual === undefined) return [`removed:${path}:${valueDigest(expected)}`];
  if (expected === undefined) return [`added:${path}:${valueDigest(actual)}`];
  if (depth >= 8 || !expected || !actual || typeof expected !== "object" || typeof actual !== "object" ||
      Array.isArray(expected) !== Array.isArray(actual)) return [`changed:${path}:${valueDigest(expected)}->${valueDigest(actual)}`];
  const left = expected as Record<string, unknown>;
  const right = actual as Record<string, unknown>;
  return [...new Set([...Object.keys(left), ...Object.keys(right)])].sort().flatMap(key => differencePaths(left[key], right[key], `${path}.${key}`, depth + 1));
}

export async function replayAgentCapture(capture: ReturnType<typeof loadAgentCapture>, binaries: string, gateway: string, signal: AbortSignal,
  invoked: () => void, protect: (key: string) => void = () => {}, cases?: z.infer<typeof enrollment>) {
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
      const invoke = (request: Exchange["request"]) => {
        const payload = Buffer.from(request.body);
        invoked();
        return send(url, base + request.path, { ...request.headers, authorization: `Bearer ${token}`,
          ...(request.method === "POST" ? { "content-length": String(payload.length) } : {}) }, payload,
        AbortSignal.any([signal, AbortSignal.timeout(15_000)]), request.method);
      };
      const results = [];
      for (const [index, exchange] of exchanges.entries()) {
        const { request, http, bytes, framing } = exchange;
        const inference = request.method === "POST" && !request.path.includes("/count_tokens");
        const session = replay.activate(`${metadata.agent}/${index + 1}`, { responses: inference ? [bytes] : [], unary: framing !== "sse", http: inference ? [http] : [] });
        let result;
        try {
          const response = await invoke(request);
          const data = await readBytes(response, responseLimit);
          const status = response.statusCode ?? 0;
          const differences: string[] = [];
          const responseType = response.headers["content-type"];
          let errorIdentity: string | undefined;
          if (status >= 400 && request.method !== "HEAD") {
            screenHTTPBody(metadata.api, "json", status, data, false, new Set([key, token]), false);
            errorIdentity = agentHTTPError(responseType, data);
          }
          if (status !== http.status) differences.push(`status:${http.status}->${status}`, ...errorIdentity ? [errorIdentity] : []);
          else if (request.method === "GET" && status === 200) {
            const includesModel = (body: Buffer) => {
              const value = JSON.parse(body.toString("utf8"));
              return typeof value.has_more === "boolean" && Array.isArray(value.data) && value.data.some((item: { id: string }) => item.id === metadata.model);
            };
            check(includesModel(bytes), "recorded discovery did not list the approved model");
            if (!includesModel(data)) differences.push("discovery.models");
          } else {
            const observedFraming = request.method === "HEAD" ? "empty" : responseType?.startsWith("text/event-stream") ? "sse" : "json";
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
          let nativeMessagesHeaders;
          if (count === 1 && session.requests.length === 1 && inference) {
            const actual = session.requests[0];
            const expected = comparableNativeRequest(metadata.api, request.body);
            const observed = comparableNativeRequest(metadata.api, actual.bodyJSON);
            differences.push(...differencePaths(expected, observed, "native-request"));
            if (metadata.api === "messages") {
              if (request.headers["anthropic-version"] !== actual.headers["anthropic-version"]) differences.push("native-headers.anthropic-version");
              const betas = (value?: string) => value?.split(",").map(beta => beta.trim()).filter(Boolean).sort() ?? [];
              const capturedBetas = betas(request.headers["anthropic-beta"]);
              const nativeBetas = betas(actual.headers["anthropic-beta"]);
              const capabilityBetas = ["context-management-2025-06-27", "interleaved-thinking-2025-05-14", "thinking-token-count-2026-05-13"];
              for (const beta of capabilityBetas) {
                if (capturedBetas.includes(beta) !== nativeBetas.includes(beta)) differences.push(`${capturedBetas.includes(beta) ? "removed" : "added"}:native-headers.anthropic-beta.${beta}`);
              }
              nativeMessagesHeaders = { capturedPath: request.path, nativePath: actual.path, capturedBetas, nativeBetas };
            }
          }
          result = { exchange: index + 1, status, count, differences, nativeMessagesHeaders, control: undefined as { status: number; count: number } | undefined,
            replayErrors: [] as string[] };
        } finally { replay.deactivate(); }
        const errors = replayRequestErrors(session);
        const control = cases?.[index]?.expectedFailure?.control;
        result.replayErrors = errors;
        if (control && result.status === 400 && result.count === 0 && errors.length === 1 && errors[0].includes("replay consumed 0 of 1 inputs")) {
          const witness = replay.activate(`${metadata.agent}/${index + 1}/admission-control`, { responses: [bytes], unary: framing !== "sse", http: [http] });
          try {
            const admitted = await invoke(admissionControl(request, control));
            await readBytes(admitted, responseLimit);
            result.control = { status: admitted.statusCode ?? 0, count: witness.requestCount };
          } finally { replay.deactivate(); }
          const controlErrors = replayRequestErrors(witness);
          if (result.control.status === 200 && result.control.count === 1 && !controlErrors.length) result.replayErrors = [];
          else result.replayErrors.push(...controlErrors);
        }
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
    if (actual.replayErrors.length || !isDeepStrictEqual(actual.differences, pinned)) return [`${c.name}: expected ${pinned.join(", ") || "no differences"}, observed ${actual.differences.join(", ") || "no differences"}${actual.replayErrors.length ? "; replay integrity failed" : ""}`];
    if (pinned.includes("native-count:1->0") && (!c.expectedFailure?.control || actual.control?.status !== 200 || actual.control.count !== 1)) {
      return [`${c.name}: the admission control did not reach its native backend`];
    }
    return [];
  });
}

if (import.meta.main) {
  const { values } = parseArgs({ options: { capture: { type: "string" }, "bin-dir": { type: "string" } } });
  check(values.capture && values["bin-dir"], "supply --capture and --bin-dir");
  const directory = resolve(values.capture);
  const enrolled = existsSync(join(directory, "replay.json")) ? loadAgentEnrollment(directory) : undefined;
  const capture = enrolled?.capture ?? loadAgentCapture(directory);
  const results = await replayAgentCapture(capture, resolve(values["bin-dir"]), resolve(import.meta.dirname, "../../../ai-gateway"),
    AbortSignal.timeout(60_000), () => {}, () => {}, enrolled?.cases);
  console.log(JSON.stringify(results, null, 2));
  if (enrolled && checkAgentReplay(enrolled.cases, results).length) process.exitCode = 1;
}
