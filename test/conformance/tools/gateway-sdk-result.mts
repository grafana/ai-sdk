import { isDeepStrictEqual } from "node:util";
import { z } from "zod";

export interface SDKResult {
  result?: unknown;
  events: unknown[];
}

type API = "chat" | "messages";
export type CatalogMode = "operator" | "customer-key";
export const publicCatalogModel = "public/conformance";

type Payload = Record<string, unknown>;
type DifferenceRule = {
  paths: string[];
  reason: string;
  when?: (value: unknown, sdk: SDKResult) => boolean;
  reference?: string | number;
  side?: "direct" | "mounted" | "both";
  goStreamResult?: true;
  operatorOnly?: true;
};

const warning = { warnings: [{ type: "deprecated", setting: "providerOptions key 'openai-compatible'", message: "Use 'openaiCompatible' instead." }] };
const noContent = (value: unknown) => value === "" || value === null;
const zero = (value: unknown) => value === 0;
const chatServingFields = ["service_tier", "system_fingerprint"];
const messagesAccountUsage = ["inference_geo", "service_tier", "speed"];
const chatUsageDetails = ["prompt_tokens_details.audio_tokens", "completion_tokens_details.audio_tokens",
  "completion_tokens_details.accepted_prediction_tokens", "completion_tokens_details.rejected_prediction_tokens"];
const chatDifferences: DifferenceRule[] = [
  { paths: chatServingFields.flatMap(key => [`result.${key}`, `events.*.${key}`]), operatorOnly: true,
    reason: "Operator catalog; customer-key catalogs should return the provider tier and fingerprint (#1341)." },
  { paths: ["events.*.obfuscation"], reason: "Native random padding carries no result data and is omitted when reframing the stream." },
  { paths: chatUsageDetails.flatMap(key => [`result.usage.${key}`, `events.*.usage.${key}`]),
    when: zero, reason: "Zero token details for unsupported audio and prediction are omitted." },
  { paths: chatServingFields.map(key => `result.${key}`), when: value => value === "", side: "both", goStreamResult: true,
    reason: "The Go stream accumulator serializes absent metadata as empty strings." },
  { paths: chatUsageDetails.map(key => `result.usage.${key}`), when: zero, side: "mounted", goStreamResult: true,
    reason: "The Go stream accumulator serializes omitted usage detail counters as zero." },
  { paths: ["events.0.choices.*.delta.content"], when: noContent, reason: "The opening chunk omits empty content." },
  { paths: ["events.0.choices.*.delta.refusal"], when: value => value === null, reason: "The opening chunk omits null refusal." },
  { paths: ["result.choices.*.message.refusal"], when: (value, sdk) => !sdk.events.length && value === null,
    reason: "An absent unary refusal is omitted." },
  { paths: ["result.choices.*.message.annotations"], when: (value, sdk) => !sdk.events.length && Array.isArray(value) && !value.length,
    reason: "Empty unary annotations are omitted." },
  { paths: ["result.grafana", "events.0.grafana"], when: value => isDeepStrictEqual(value, warning), side: "mounted",
    reason: "Gateway adds its provider-option deprecation warning under grafana.warnings." },
];

const messagesDifferences: DifferenceRule[] = [
  { paths: ["result.model", "events.#message_start.message.model"], when: value => typeof value === "string", reference: publicCatalogModel,
    operatorOnly: true, reason: "Operator catalog; customer-key catalogs should return the served model (#1343)." },
  { paths: ["events.#message_delta.usage.input_tokens"], when: (value, sdk) => typeof value === "number" && value === at(sdk.result, "usage.input_tokens"),
    side: "both", reason: "A terminal delta may repeat the final input token count." },
  { paths: ["result.container", "events.#message_start.message.container", "events.#message_delta.delta.container"],
    reason: "Container handles are withheld until supported customer continuation exists (#1318, #1319)." },
  { paths: ["result.diagnostics", "events.#message_start.message.diagnostics"], reason: "Opaque diagnostics are not exposed." },
  { paths: messagesAccountUsage.flatMap(key => [`result.usage.${key}`, `events.#message_start.message.usage.${key}`]),
    operatorOnly: true, reason: "Operator catalog; customer-key catalogs should return provider geography, tier and speed (#1336)." },
  { paths: ["cache_creation_input_tokens", "cache_read_input_tokens"].flatMap(key =>
    [`result.usage.${key}`, `events.#message_start.message.usage.${key}`, `events.#message_delta.usage.${key}`]),
    when: zero, reason: "Zero cache usage is omitted." },
  { paths: ["result.usage.cache_creation", "events.#message_start.message.usage.cache_creation"], when: value => {
    const split = record(value);
    return !!split && Object.keys(split).length === 2 && typeof split.ephemeral_5m_input_tokens === "number" &&
      typeof split.ephemeral_1h_input_tokens === "number";
  }, reason: "Internal usage does not represent the short/long TTL split." },
  { paths: ["result.content.#tool_use.caller", "events.#content_block_start.content_block.#tool_use.caller"],
    when: value => isDeepStrictEqual(value, { type: "direct" }),
    reason: "An omitted caller means direct invocation." },
];

const jsonObject = z.unknown().refine(value => !!record(value) && !Array.isArray(value), "expected SDK payload object");
const capture = z.object({ completed: z.literal(true), error: z.undefined().optional(), sdk: z.object({ result: jsonObject, events: z.array(jsonObject) }) });

const nonempty = (value: unknown) => typeof value === "string" && value.length > 0;
const missing = (value: unknown) => value === undefined;
const nullValue = (value: unknown) => value === null;
const nativeModel = (value: unknown) => nonempty(value) && value !== publicCatalogModel;
const publicModel = (value: unknown) => value === publicCatalogModel;
type Gap = { api: API; customerOnly?: true; issue: number; event?: "message_start" | "message_delta";
  paths: string[][]; applies: (value: unknown) => boolean; observed: (value: unknown) => boolean };
const gaps: Gap[] = [
  { api: "chat", customerOnly: true, issue: 1341, paths: chatServingFields.flatMap(key => [["result", key], ["events", key]]),
    applies: nonempty, observed: missing },
  { api: "messages", customerOnly: true, issue: 1336, paths: messagesAccountUsage.map(key => ["result", "usage", key]),
    applies: nonempty, observed: missing },
  { api: "messages", customerOnly: true, issue: 1336, event: "message_start", paths: messagesAccountUsage.map(key => ["events", "message", "usage", key]),
    applies: nonempty, observed: missing },
  { api: "messages", issue: 1342, paths: [["result", "stop_details"]], applies: nullValue, observed: missing },
  { api: "messages", issue: 1342, event: "message_start", paths: [["events", "message", "stop_details"]], applies: nullValue, observed: missing },
  { api: "messages", issue: 1342, event: "message_delta", paths: [["events", "delta", "stop_details"]], applies: nullValue, observed: missing },
  { api: "messages", customerOnly: true, issue: 1343, paths: [["result", "model"]], applies: nativeModel, observed: publicModel },
  { api: "messages", customerOnly: true, issue: 1343, event: "message_start", paths: [["events", "message", "model"]], applies: nativeModel, observed: publicModel },
  { api: "messages", issue: 1336, event: "message_start", paths: [["events", "message", "usage", "output_tokens"]],
    applies: (value: unknown) => typeof value === "number" && Number.isSafeInteger(value) && value > 0, observed: zero },
];

function record(value: unknown): Payload | undefined {
  return value && typeof value === "object" ? value as Payload : undefined;
}

function at(value: unknown, path: string): unknown {
  return path.split(".").reduce<unknown>((parent, key) => record(parent)?.[key], value);
}

function normalizeField(value: unknown, [key, ...rest]: string[], when = (_: unknown) => true, replacement?: string | number) {
  const parent = record(value);
  if (!parent || key === undefined) return;
  if (key === "*" || key.startsWith("#")) {
    for (const item of Array.isArray(value) ? value : [value]) {
      if (key === "*" || at(item, "type") === key.slice(1)) normalizeField(item, rest, when, replacement);
    }
  } else if (rest.length) normalizeField(parent[key], rest, when, replacement);
  else if (Object.hasOwn(parent, key) && when(parent[key])) {
    if (replacement === undefined) delete parent[key];
    else parent[key] = replacement;
  }
}

function onlyFields(value: unknown, fields: string[]) {
  const object = record(value);
  return !!object && !Array.isArray(object) && Object.keys(object).every(key => fields.includes(key));
}

function plainChatChoice(event: unknown) {
  const choice = at(event, "choices.0");
  if (at(event, "choices.length") === 1 && at(choice, "finish_reason") === null && at(event, "usage") == null &&
    onlyFields(event, ["id", "model", "object", "created", "choices", "usage", "service_tier", "system_fingerprint"]) &&
    onlyFields(choice, ["index", "delta", "finish_reason", "logprobs"])) return record(choice);
}

function fragmentPath(event: unknown, api: API): string | undefined {
  if (api === "messages") {
    if (at(event, "type") !== "content_block_delta" || !onlyFields(event, ["type", "index", "delta"])) return;
    const delta = record(at(event, "delta"));
    const field = delta?.type === "text_delta" ? "text" : delta?.type === "input_json_delta" ? "partial_json"
      : delta?.type === "thinking_delta" ? "thinking" : delta?.type === "signature_delta" ? "signature" : undefined;
    if (field && onlyFields(delta, ["type", field])) return `delta.${field}`;
    return;
  }
  const choice = plainChatChoice(event);
  if (!choice || choice.logprobs != null) return;
  const delta = choice.delta;
  const tool = at(delta, "tool_calls.0");
  if (onlyFields(delta, ["tool_calls"]) && at(delta, "tool_calls.length") === 1 &&
      onlyFields(tool, ["index", "id", "type", "function"]) && onlyFields(at(tool, "function"), ["name", "arguments"])) {
    return "choices.0.delta.tool_calls.0.function.arguments";
  }
  if (onlyFields(delta, ["content"]) && typeof at(delta, "content") === "string") return "choices.0.delta.content";
  if (onlyFields(delta, ["refusal"]) && typeof at(delta, "refusal") === "string") return "choices.0.delta.refusal";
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
  const choice = plainChatChoice(first);
  const delta = record(choice?.delta);
  if (!choice || delta?.role !== "assistant" || Object.keys(delta).length === 1 ||
      !onlyFields(delta, ["role", "content", "refusal", "tool_calls"])) return;
  const tail = structuredClone(first);
  normalizeField(tail, ["choices", "0", "delta", "role"]);
  choice.delta = { role: delta.role };
  if (Object.hasOwn(choice, "logprobs")) choice.logprobs = null;
  events.splice(1, 0, tail);
}

function splitChatTools(event: unknown) {
  const choice = plainChatChoice(event);
  const calls = at(choice, "delta.tool_calls");
  if (!choice || choice.logprobs != null || !onlyFields(choice.delta, ["tool_calls"]) || !Array.isArray(calls) || calls.length < 2 ||
    !calls.every(call => onlyFields(call, ["index", "function"]) && onlyFields(at(call, "function"), ["arguments"]) &&
      typeof at(call, "function.arguments") === "string")) return [event];
  return calls.map(call => ({ ...record(event), choices: [{ ...choice, delta: { tool_calls: [call] } }] }));
}

function normalize(sdk: SDKResult, api: API, direct: boolean, go: boolean, catalog: CatalogMode) {
  const value = structuredClone(sdk);
  for (const { paths, when, reference, side = "direct", goStreamResult, operatorOnly } of api === "chat" ? chatDifferences : messagesDifferences) {
    if (side !== "both" && side !== (direct ? "direct" : "mounted")) continue;
    if (goStreamResult && (!go || !sdk.events.length)) continue;
    if (operatorOnly && catalog !== "operator") continue;
    for (const path of paths) normalizeField(value, path.split("."), when && (field => when(field, value)), reference);
  }
  if (api === "chat") {
    splitChatOpening(value.events);
    value.events = value.events.flatMap(splitChatTools);
  }
  value.events = mergeFragments(value.events, api);
  return value;
}

export function compareSDKResults(observed: unknown, expected: unknown, api: API, go = false, catalog: CatalogMode = "operator") {
  const turns = (value: unknown, direct: boolean) => (Array.isArray(value) ? value : [value])
    .map(turn => normalize(capture.parse(turn).sdk, api, direct, go, catalog));
  const differences: string[] = [];
  const expectedFailures: { issue: number; difference: string }[] = [];
  const applicable = gaps.filter(gap => gap.api === api && (!gap.customerOnly || catalog === "customer-key"));
  const compare = (actual: unknown, reference: unknown, path: (number | string)[], event?: unknown) => {
    const [, , scope, index, ...suffix] = path;
    const field = typeof index === "number" && scope === "events" ? [scope, ...suffix] : path.slice(2);
    const gap = applicable.find(rule => (rule.event === undefined || rule.event === event) && rule.applies(reference) &&
      rule.paths.some(candidate => isDeepStrictEqual(candidate, field)));
    const location = () => path.map((segment, i) => typeof segment === "string" && /^[A-Za-z_][A-Za-z0-9_]*$/.test(segment)
      ? `${i ? "." : ""}${segment}` : `[${JSON.stringify(segment)}]`).join("");
    const description = () => `${location()}: observed ${JSON.stringify(actual) ?? "(missing)"}; expected ${JSON.stringify(reference) ?? "(missing)"}`;
    if (gap?.observed(actual)) {
      expectedFailures.push({ issue: gap.issue, difference: description() });
      return;
    }
    if (gap && isDeepStrictEqual(actual, reference)) {
      differences.push(`${location()}: expected failure did not reproduce (#${gap.issue})`);
      return;
    }
    if (Array.isArray(actual) && Array.isArray(reference)) {
      compare(actual.length, reference.length, [...path, "length"], event);
      for (let i = 0; i < Math.max(actual.length, reference.length); i++) {
        const type = at(reference[i], "type");
        const sameEvent = path.length === 3 && scope === "events" && type === at(actual[i], "type");
        compare(actual[i], reference[i], [...path, i], sameEvent ? type : event);
      }
      return;
    }
    if (actual && typeof actual === "object" && !Array.isArray(actual) && reference && typeof reference === "object" && !Array.isArray(reference)) {
      const a = actual as Payload;
      const b = reference as Payload;
      for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
        compare(Object.hasOwn(a, key) ? a[key] : undefined, Object.hasOwn(b, key) ? b[key] : undefined, [...path, key], event);
      }
      return;
    }
    if (!isDeepStrictEqual(actual, reference)) differences.push(description());
  };
  compare(turns(observed, false), turns(expected, true), ["exchanges"]);
  return { differences, expectedFailures };
}
