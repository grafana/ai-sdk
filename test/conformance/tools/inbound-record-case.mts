import { parse } from "yaml";
import { z } from "zod";

const name = z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/);
const model = z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,159}$/);
const body = z.record(z.string(), z.json());
const expectation = z.strictObject({
  nativeStatus: z.union([z.literal(200), z.literal(400), z.literal(404), z.literal(422)]).default(200),
  clientStatus: z.union([z.literal(200), z.literal(400), z.literal(404), z.literal(422), z.literal(424)]).default(200),
  streamError: z.boolean().default(false),
});
const initial = z.strictObject({ request: body, expect: expectation.optional() });
const next = z.strictObject({
  input: z.union([z.string(), z.array(z.json())]).optional(),
  toolResults: z.array(z.strictObject({ name: z.string().min(1), output: z.json() })).max(16).optional(),
  options: body.optional(),
  chatAssistantHistory: z.literal("agent").optional(),
  expect: expectation.optional(),
});
const recording = z.strictObject({
  name, api: z.enum(["chat", "messages", "responses"]), mode: z.enum(["direct", "gateway"]),
  backend: z.discriminatedUnion("provider", [
    z.strictObject({ provider: z.enum(["anthropic", "openai"]), model }),
    z.strictObject({ provider: z.literal("bedrock"), model, region: z.string().regex(/^[a-z]{2}-[a-z]+-[1-9][0-9]?$/) }),
    z.strictObject({ provider: z.literal("vertex"), model, project: name, location: z.string().regex(/^(?:global|[a-z]+-[a-z]+[1-9][0-9]?)$/) }),
  ]),
  limits: z.strictObject({ maxOutputTokens: z.int().min(1).max(4096), maxRequestBytes: z.int().min(1).max(1024 * 1024), estimatedUSD: z.number().positive().max(10) }),
  turns: z.tuple([initial], next).refine(turns => turns.length <= 4),
});
const run = z.strictObject({ cases: z.array(recording).min(1).max(8) });

export type RecordingCase = z.infer<typeof recording>;
export type NativeBody = z.infer<typeof body>;
export type Followup = z.infer<typeof next>;
export type API = RecordingCase["api"];
export class RecordingError extends Error {}

const transportCodes = new Set([
  "ABORT_ERR", "EACCES", "EAI_AGAIN", "ECONNABORTED", "ECONNREFUSED", "ECONNRESET", "EHOSTUNREACH", "ENETUNREACH",
  "ENOTFOUND", "EPERM", "EPIPE", "ETIMEDOUT", "UND_ERR_BODY_TIMEOUT", "UND_ERR_CONNECT_TIMEOUT", "UND_ERR_HEADERS_TIMEOUT",
  "UND_ERR_SOCKET", "CERT_HAS_EXPIRED", "DEPTH_ZERO_SELF_SIGNED_CERT", "ERR_TLS_CERT_ALTNAME_INVALID",
  "SELF_SIGNED_CERT_IN_CHAIN", "UNABLE_TO_GET_ISSUER_CERT_LOCALLY", "UNABLE_TO_VERIFY_LEAF_SIGNATURE",
]);

export function transportFailure(stage: "official SDK" | "native HTTP", error: unknown,
  kind: "Error" | "APIConnectionError" | "APIConnectionTimeoutError" = "Error") {
  for (let depth = 0; depth < 6 && error && typeof error === "object"; depth++) {
    if (error instanceof RecordingError) return error;
    const { code, cause } = error as { code?: unknown; cause?: unknown };
    if (typeof code === "string" && transportCodes.has(code)) return new RecordingError(`${stage} transport failed (${code})`);
    error = cause;
  }
  return new RecordingError(`${stage} transport failed (${kind})`);
}

export function check(condition: unknown, message: string): asserts condition {
  if (!condition) throw new RecordingError(message);
}

export function screenPublic(value: unknown, secrets: ReadonlySet<string> = new Set(), depth = 0) {
  check(depth < 64, "recording data exceeds the screening depth");
  if (typeof value === "string") {
    check(![...secrets].some(secret => secret && value.includes(secret)) &&
      !/(?:\$\{[A-Z][A-Z0-9_]*\}|sk-(?:proj-|svcacct-)?[\w-]{16,}|eyJ[\w-]+\.[\w-]+\.[\w-]+|-----BEGIN [ A-Z]*PRIVATE KEY-----|(?:AKIA|ASIA)[A-Z0-9]{16})/i.test(value) &&
      !(value.includes("@") && /[\w.+-]{1,64}@[\w.-]{1,253}\.[a-z]{2,}/i.test(value)),
    "recording failed sensitive-content screening");
    if (/^\s*[\[{]/.test(value)) {
      let decoded: unknown;
      try { decoded = JSON.parse(value); }
      catch { return; }
      screenPublic(decoded, secrets, depth + 1);
    }
  } else if (value && typeof value === "object") {
    for (const [key, item] of Object.entries(value)) {
      check(!/^(?:authorization|x-api-key|api[_-]?key|access[_-]?token|refresh[_-]?token|x-amz-security-token|client[_-]?secret|private[_-]?key)$/i.test(key),
        "recording data contains a credential field");
      screenPublic(key, secrets, depth + 1);
      screenPublic(item, secrets, depth + 1);
    }
  }
}

export function tokenLimit(api: API, request: NativeBody) {
  const fields = api === "chat" ? ["max_tokens", "max_completion_tokens"] : [api === "messages" ? "max_tokens" : "max_output_tokens"];
  const values = fields.filter(key => Object.hasOwn(request, key)).map(key => request[key]);
  return values.length === 1 && typeof values[0] === "number" ? values[0] : NaN;
}

function checkExternalInputs(value: unknown) {
  if (!value || typeof value !== "object") return;
  for (const [key, item] of Object.entries(value)) {
    if (typeof item === "string" && /^(?:url|image_url|file_url)$/i.test(key)) {
      check(/^data:image\/(?:png|jpeg|webp|gif);base64,[A-Za-z0-9+/]+={0,2}$/.test(item), "recording permits only inline image data");
    }
    check(!["file_id", "fileId", "s3Location", "s3Uri", "server_url"].includes(key), "recording cannot reference external resources");
    if (!["schema", "input_schema", "parameters"].includes(key)) checkExternalInputs(item);
  }
}

const requestKeys = {
  chat: "messages model stream tools tool_choice store max_tokens max_completion_tokens temperature top_p stop n logprobs top_logprobs frequency_penalty presence_penalty parallel_tool_calls reasoning_effort response_format stream_options prompt_cache_key prompt_cache_retention seed",
  messages: "messages model stream tools tool_choice max_tokens system thinking temperature top_p top_k stop_sequences cache_control output_config output_format betas anthropic_version anthropic_beta",
  responses: "input model stream tools tool_choice store max_output_tokens instructions include reasoning text temperature top_p top_logprobs parallel_tool_calls truncation prompt_cache_key prompt_cache_retention stream_options",
  bedrock: "messages system inferenceConfig toolConfig additionalModelRequestFields additionalModelResponseFieldPaths requestMetadata performanceConfig serviceTier",
};

export function checkLocalRequest(request: NativeBody, api: API | "bedrock") {
  check(Object.keys(request).every(key => requestKeys[api].split(" ").includes(key)), "request uses fields outside the stateless recording boundary");
  if (api === "responses" && Array.isArray(request.input)) {
    check(request.input.every(item => item && typeof item === "object" && !Array.isArray(item) &&
      [undefined, "message", "reasoning", "function_call", "function_call_output"].includes(item.type as string | undefined)),
    "recording cannot load stored items or provider-hosted tools");
  }
  if (api === "bedrock" && request.additionalModelRequestFields) checkLocalRequest(request.additionalModelRequestFields as NativeBody, "messages");
  check(request.tools === undefined || (Array.isArray(request.tools) && request.tools.every(tool => tool && typeof tool === "object" && !Array.isArray(tool) &&
    (api === "messages" ? (tool.type === undefined || tool.type === "custom") && typeof tool.name === "string" : tool.type === "function"))),
  "recording runs only declared local function tools");
  checkExternalInputs(request);
}

export function checkRequest(c: RecordingCase, request: NativeBody) {
  const requestedModel = c.mode === "direct" ? c.backend.model : "conformance";
  check(request.model === requestedModel, "request model differs from the approved model");
  const tokens = tokenLimit(c.api, request);
  check(Number.isSafeInteger(tokens) && tokens > 0 && tokens <= c.limits.maxOutputTokens, "request has no approved output token limit");
  check(Buffer.byteLength(JSON.stringify(request)) <= c.limits.maxRequestBytes, "request exceeds the planned byte limit");
  check(request.stream === undefined || typeof request.stream === "boolean", "request stream must be boolean");
  check(request.n === undefined || request.n === 1, "recording supports one completion per turn");
  check(c.api === "messages" || request.store === false, "OpenAI-shaped requests must explicitly set store: false");
  checkLocalRequest(request, c.api);
}

export function loadRecordingCases(raw: string) {
  check(Buffer.byteLength(raw) <= 2 * 1024 * 1024, "recording case file is too large");
  let value: unknown;
  try { value = parse(raw, { maxAliasCount: 0 }); }
  catch { throw new RecordingError("invalid recording YAML"); }
  screenPublic(value);
  const parsed = run.safeParse(value);
  check(parsed.success, "invalid recording case shape");
  const { cases } = parsed.data;
  check(new Set(cases.map(c => c.name)).size === cases.length, "duplicate recording case");
  for (const c of cases) {
    const [first, ...later] = c.turns;
    check(c.mode === "gateway" || c.backend.provider === (c.api === "messages" ? "anthropic" : "openai"),
      "direct recording requires a matching native API");
    const history = c.api === "responses" ? "input" : "messages";
    const initialHistory = first.request[history];
    check(Array.isArray(initialHistory) || (c.api === "responses" && typeof initialHistory === "string"), "missing initial native history");
    let request = first.request;
    for (const [index, turn] of c.turns.entries()) {
      if (index > 0) {
        const follow = later[index - 1];
        check(![history, "model", "previous_response_id"].some(key => Object.hasOwn(follow.options ?? {}, key)), "follow-up cannot override continued history or model");
        check(follow.input !== undefined || follow.toolResults?.length, "follow-up needs user input or local tool results");
        check(follow.chatAssistantHistory === undefined || c.api === "chat", "agent-shaped assistant history is supported only for Chat");
        checkExternalInputs(follow.input);
        request = { ...request, ...follow.options };
      }
      checkRequest(c, request);
      if (turn.expect?.nativeStatus !== undefined) {
        check(c.mode === "gateway" || turn.expect.nativeStatus === turn.expect.clientStatus, "direct HTTP statuses must agree");
        check(turn.expect.nativeStatus === 200 && turn.expect.clientStatus === 200 && !turn.expect.streamError || index === c.turns.length - 1,
          "only the final turn can expect a failure");
      }
      check(!turn.expect?.streamError || (request.stream === true && turn.expect.nativeStatus === 200 && turn.expect.clientStatus === 200), "in-stream errors need an HTTP 200 stream");
    }
  }
  return cases;
}
