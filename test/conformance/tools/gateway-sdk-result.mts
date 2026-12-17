import { isDeepStrictEqual } from "node:util";
import { z } from "zod";

export interface SDKResult {
  result?: unknown;
  events: unknown[];
}

type API = "chat" | "messages";
type Payload = Record<string, unknown>;
type DifferenceRule = {
  paths: string[];
  reason: string;
  when?: (value: unknown, sdk: SDKResult) => boolean;
  reference?: string | number;
};

const warning = { warnings: [{ type: "deprecated", setting: "providerOptions key 'openai-compatible'", message: "Use 'openaiCompatible' instead." }] };
const noContent = (value: unknown) => value === "" || value === null;
const zero = (value: unknown) => value === 0;
const chatDifferences: DifferenceRule[] = [
  { paths: ["result.service_tier", "result.system_fingerprint", "events.*.service_tier", "events.*.system_fingerprint", "events.*.obfuscation"],
    reason: "Backend routing, fingerprint and random stream padding are not exposed." },
  { paths: ["prompt_tokens_details.audio_tokens", "completion_tokens_details.audio_tokens", "completion_tokens_details.accepted_prediction_tokens",
    "completion_tokens_details.rejected_prediction_tokens"].flatMap(key => [`result.usage.${key}`, `events.*.usage.${key}`]),
    when: zero, reason: "Zero token details for unsupported audio and prediction are omitted." },
  { paths: ["events.0.choices.*.delta.content"], when: noContent, reason: "The opening chunk omits empty content." },
  { paths: ["events.0.choices.*.delta.refusal"], when: value => value === null, reason: "The opening chunk omits null refusal." },
  { paths: ["result.choices.*.message.refusal"], when: (value, sdk) => !sdk.events.length && value === null,
    reason: "An absent unary refusal is omitted." },
  { paths: ["result.choices.*.message.annotations"], when: (value, sdk) => !sdk.events.length && Array.isArray(value) && !value.length,
    reason: "Empty unary annotations are omitted." },
  { paths: ["result.grafana", "events.0.grafana"], when: value => isDeepStrictEqual(value, warning),
    reason: "Gateway adds its provider-option deprecation warning under grafana.warnings." },
];

const messagesDifferences: DifferenceRule[] = [
  { paths: ["result.model", "events.*.message.model"], when: value => typeof value === "string", reference: "public/conformance",
    reason: "Messages returns the public catalog model instead of the backend model." },
  { paths: ["events.*.message.usage.output_tokens"], when: value => typeof value === "number", reference: 0,
    reason: "Gateway starts output usage at zero; final usage still matches." },
  { paths: ["events.*.usage.input_tokens"], when: (value, sdk) => typeof value === "number" && value === at(sdk.result, "usage.input_tokens"),
    reason: "A terminal delta may repeat the final input token count." },
  { paths: ["container", "stop_details", "diagnostics"].flatMap(key => [`result.${key}`, `events.*.message.${key}`, `events.*.delta.${key}`]),
    reason: "Backend container, stop details and diagnostics are not exposed." },
  { paths: ["inference_geo", "service_tier", "speed"].flatMap(key => [`result.usage.${key}`, `events.*.message.usage.${key}`]),
    reason: "Backend geography, tier and speed are not exposed." },
  { paths: ["cache_creation_input_tokens", "cache_read_input_tokens"].flatMap(key => [`result.usage.${key}`, `events.*.message.usage.${key}`, `events.*.usage.${key}`]),
    when: zero, reason: "Zero cache usage is omitted." },
  { paths: ["result.usage.cache_creation", "events.*.message.usage.cache_creation"], when: value => {
    const split = record(value);
    return !!split && Object.keys(split).length === 2 && typeof split.ephemeral_5m_input_tokens === "number" &&
      typeof split.ephemeral_1h_input_tokens === "number";
  }, reason: "Internal usage does not represent the short/long TTL split." },
  { paths: ["result.content.*.caller", "events.*.content_block.caller"], when: value => isDeepStrictEqual(value, { type: "direct" }),
    reason: "An omitted caller means direct invocation." },
];

const jsonObject = z.unknown().refine(value => !!record(value) && !Array.isArray(value), "expected SDK payload object");
const capture = z.object({ sdk: z.object({ result: jsonObject, events: z.array(jsonObject) }) });

function record(value: unknown): Payload | undefined {
  return value && typeof value === "object" ? value as Payload : undefined;
}

function at(value: unknown, path: string): unknown {
  return path.split(".").reduce<unknown>((parent, key) => record(parent)?.[key], value);
}

function normalizeField(value: unknown, [key, ...rest]: string[], when = (_: unknown) => true, replacement?: string | number) {
  const parent = record(value);
  if (!parent || key === undefined) return;
  if (key === "*") {
    if (Array.isArray(value)) for (const item of value) normalizeField(item, rest, when, replacement);
  } else if (rest.length) normalizeField(parent[key], rest, when, replacement);
  else if (Object.hasOwn(parent, key) && when(parent[key])) {
    if (replacement === undefined) delete parent[key];
    else parent[key] = replacement;
  }
}

function fragmentPath(event: unknown, api: API): string | undefined {
  if (api === "messages") {
    if (at(event, "type") !== "content_block_delta") return;
    const type = at(event, "delta.type");
    switch (type) {
      case "text_delta": return "delta.text";
      case "input_json_delta": return "delta.partial_json";
      case "thinking_delta": return "delta.thinking";
      case "signature_delta": return "delta.signature";
    }
    return;
  }
  if (at(event, "choices.length") !== 1 || at(event, "choices.0.finish_reason") !== null) return;
  const delta = at(event, "choices.0.delta");
  if (Object.keys(record(delta) ?? {}).length !== 1) return;
  if (at(delta, "tool_calls.length") === 1) return "choices.0.delta.tool_calls.0.function.arguments";
  if (typeof at(delta, "content") === "string") return "choices.0.delta.content";
  if (typeof at(delta, "refusal") === "string") return "choices.0.delta.refusal";
}

function mergeFragments(events: unknown[], api: API) {
  const merged: unknown[] = [];
  for (const event of events) {
    const path = fragmentPath(event, api);
    const fragment = path && at(event, path);
    const index = at(event, "index");
    if (path === "delta.partial_json" && fragment === "" && typeof index === "number" && Number.isInteger(index) && index >= 0 &&
      isDeepStrictEqual(event, { type: "content_block_delta", index, delta: { type: "input_json_delta", partial_json: "" } })) continue;
    const previous = merged.at(-1);
    const earlier = path && at(previous, path);
    if (path && typeof fragment === "string" && typeof earlier === "string" && fragmentPath(previous, api) === path) {
      const a = structuredClone(previous);
      const b = structuredClone(event);
      normalizeField(a, path.split("."));
      normalizeField(b, path.split("."));
      if (path.endsWith(".function.arguments")) {
        const tool = "choices.0.delta.tool_calls.0";
        const identity = ["id", "type", "function.name"].map(key => `${tool}.${key}`);
        if (identity.some(key => at(b, key) !== undefined)) {
          merged.push(event);
          continue;
        }
        for (const key of identity) normalizeField(a, key.split("."));
      }
      if (isDeepStrictEqual(a, b)) {
        const dot = path.lastIndexOf(".");
        record(at(previous, path.slice(0, dot)))![path.slice(dot + 1)] = earlier + fragment;
        continue;
      }
    }
    merged.push(event);
  }
  return merged;
}

function splitChatOpening(events: unknown[]) {
  const first = events[0];
  const opening = at(first, "choices.0.delta");
  const delta = record(opening);
  if (at(first, "choices.length") !== 1 || !delta || delta.role !== "assistant" || Object.keys(delta).length === 1) return;
  const tail = structuredClone(first);
  normalizeField(tail, ["choices", "0", "delta", "role"]);
  for (const key of Object.keys(delta)) if (key !== "role") delete delta[key];
  events.splice(1, 0, tail);
}

function normalize(sdk: SDKResult, api: API, direct: boolean) {
  const value = structuredClone(sdk);
  for (const { paths, when, reference } of api === "chat" ? chatDifferences : messagesDifferences) {
    if (reference !== undefined && !direct) continue;
    for (const path of paths) normalizeField(value, path.split("."), when && (field => when(field, value)), reference);
  }
  if (api === "chat") splitChatOpening(value.events);
  value.events = mergeFragments(value.events, api);
  return value;
}

export function sdkResultDifferences(observed: unknown, expected: unknown, api: API): string[] {
  const turns = (value: unknown, direct: boolean) => (Array.isArray(value) ? value : [value])
    .map(turn => normalize(capture.parse(turn).sdk, api, direct));
  const differences: string[] = [];
  const compare = (actual: unknown, reference: unknown, path: string) => {
    if (isDeepStrictEqual(actual, reference)) return;
    if (Array.isArray(actual) && Array.isArray(reference)) {
      compare(actual.length, reference.length, `${path}.length`);
      for (let i = 0; i < Math.max(actual.length, reference.length); i++) compare(actual[i], reference[i], `${path}[${i}]`);
      return;
    }
    if (actual && typeof actual === "object" && !Array.isArray(actual) && reference && typeof reference === "object" && !Array.isArray(reference)) {
      const a = actual as Payload;
      const b = reference as Payload;
      for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
        compare(Object.hasOwn(a, key) ? a[key] : undefined, Object.hasOwn(b, key) ? b[key] : undefined, `${path}.${key}`);
      }
      return;
    }
    differences.push(`${path}: observed ${JSON.stringify(actual) ?? "(missing)"}; expected ${JSON.stringify(reference) ?? "(missing)"}`);
  };
  compare(turns(observed, false), turns(expected, true), "exchanges");
  return differences;
}
