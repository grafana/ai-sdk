import { execFileSync } from "node:child_process";
import { object, type Catalog, type Provider } from "./model-capabilities-export.mts";

type Render = (value: unknown, path: string) => string;
type Fields = Record<string, Render | { optional: Render }>;
const optional = (render: Render) => ({ optional: render });
const pointer = (render: Render): Render => (value, path) => `new(${render(value, path)})`;

function string(value: unknown, path: string): string {
  if (typeof value !== "string") throw new Error(`${path}: expected string`);
  return JSON.stringify(value);
}

function bool(value: unknown, path: string): string {
  if (typeof value !== "boolean") throw new Error(`${path}: expected boolean`);
  return String(value);
}

function integer(value: unknown, path: string): string {
  if (!Number.isSafeInteger(value)) throw new Error(`${path}: expected integer`);
  return String(value);
}

function list(type: string, render: Render): Render {
  return (value, path) => {
    if (!Array.isArray(value)) throw new Error(`${path}: expected array`);
    return `[]${type}{${value.map((item, i) => render(item, `${path}[${i}]`)).join(",")}}`;
  };
}

function fieldsOf(value: unknown, keys: readonly string[], path: string): Catalog {
  const fields = object(value, path);
  for (const key of Object.keys(fields)) {
    if (!keys.includes(key)) throw new Error(`${path}.${key}: unexpected field`);
  }
  return fields;
}

function structure(type: string, schema: Fields): Render {
  return (value, path) => {
    const fields = fieldsOf(value, Object.keys(schema), path);
    const body = Object.entries(schema).map(([key, rule]) => {
      const field = `${path}.${key}`;
      if (!Object.hasOwn(fields, key)) {
        if (typeof rule !== "function") return "";
        throw new Error(`${field}: missing field`);
      }
      const render = typeof rule === "function" ? rule : rule.optional;
      return `${key[0].toUpperCase()}${key.slice(1)}: ${render(fields[key], field)},\n`;
    }).join("");
    return `provider.${type}{\n${body}}`;
  };
}

function capability(value: unknown, path: string): string {
  const state = value === true ? "Supported" : value === false ? "Unsupported" : value === "unknown" ? "Unknown" : undefined;
  if (state) return `provider.ModelCapability{State: provider.Capability${state}}`;
  const condition = fieldsOf(value, ["condition"], path).condition;
  if (typeof condition !== "string" || !condition) throw new Error(`${path}: expected nonempty condition text`);
  return `provider.ModelCapability{State: provider.CapabilityConditional, Condition: ${string(condition, path)}}`;
}

function language(endpoint: "messages" | "responses" | "chat"): Render {
  const anthropic = endpoint === "messages";
  return structure("LanguageCapabilities", {
    inputs: structure("LanguageInputs", {
      image: capability, audio: capability, ...(!anthropic && { video: pointer(capability) }),
    }),
    objectGeneration: capability,
    tools: structure("LanguageTools", {
      usage: capability, streaming: capability,
      ...(anthropic ? {
        forcedChoice: pointer(bool), computerUse: pointer(capability), webSearch: pointer(capability), toolSearch: pointer(capability),
      } : { withReasoning: pointer(bool) }),
      ...(endpoint === "responses" && { async: pointer(bool), videoRead: pointer(bool) }),
    }),
    reasoning: structure("LanguageReasoning", {
      support: capability, efforts: optional(list("string", string)),
      ...(anthropic && {
        adaptive: pointer(bool), budget: pointer(bool), canDisable: pointer(bool),
        canDisableAboveHighEffort: pointer(bool), betweenTools: pointer(bool),
      }),
    }),
    sampling: structure("LanguageSampling", {
      temperature: capability, topP: capability, ...(anthropic && { topK: pointer(capability) }), logprobs: capability,
    }),
    ...(anthropic ? {
      structuredOutput: pointer(structure("LanguageStructuredOutput", { native: bool })),
      compaction: pointer(capability),
    } : {
      serviceTiers: pointer(structure("LanguageServiceTiers", { flex: bool, priority: bool })),
      promptCache: pointer(structure("LanguagePromptCache", { retention: bool, options: capability })),
    }),
    ...(endpoint === "responses" && { configurationUpdates: pointer(bool) }),
  });
}

function enumerated(prefix: string, values: Record<string, string>): Render {
  return (value, path) => {
    if (typeof value !== "string" || !Object.hasOwn(values, value)) throw new Error(`${path}: unexpected ${prefix} value`);
    return `provider.${prefix}${values[value]}`;
  };
}

const realtime = structure("RealtimeCapabilities", {
  conversation: enumerated("RealtimeConversation", { continuous: "Continuous", "turn-based": "TurnBased" }),
  transports: list("provider.RealtimeTransport", enumerated("RealtimeTransport", { websocket: "Websocket", webrtc: "WebRTC" })),
  connections: list("provider.RealtimeConnection", enumerated("RealtimeConnection", {
    "client-secret-websocket": "ClientSecretWebsocket", "server-websocket": "ServerWebsocket", webrtc: "WebRTC",
  })),
});

const image = structure("ImageCapabilities", {
  sizes: (value, path) => Array.isArray(value)
    ? `provider.ImageSizes{Presets: ${list("string", string)(value, path)}}`
    : structure("ImageSizes", { description: string })(value, path),
  fileInput: capability, maskInput: capability, maxImagesPerCall: optional(pointer(integer)),
});

const endpoints: Record<string, { operation: string; render: Render; options?: boolean }> = {
  messages: { operation: "language", render: language("messages"), options: true },
  responses: { operation: "language", render: language("responses"), options: true },
  chat: { operation: "language", render: language("chat") },
  embedding: { operation: "embedding", render: structure("EmbeddingCapabilities", { defaultDimensions: integer, customDimensions: capability }) },
  image: { operation: "image", render: image },
  transcription: { operation: "transcription", render: structure("TranscriptionCapabilities", {
    transcription: capability, streaming: capability, duration: capability, segments: capability, language: capability,
    streamingDelay: optional(pointer(capability)),
  }) },
  speechTranslation: { operation: "speechTranslation", render: structure("SpeechTranslationCapabilities", {
    translatedAudio: capability, translatedText: capability, sourceTranscript: capability,
  }) },
  speech: { operation: "speech", render: structure("SpeechCapabilities", { instructions: capability }) },
  decision: { operation: "decision", render: structure("DecisionCapabilities", {
    questionTypes: structure("DecisionQuestionTypes", { boolean: capability, choice: capability, score: capability, box: capability }),
    inputs: structure("DecisionInputs", { image: capability }), reasoning: capability, maxOutputTokens: capability,
  }) },
  realtime: { operation: "realtime", render: realtime },
  live: { operation: "realtime", render: realtime },
};

const option = structure("ModelProviderOption", { description: string, support: capability });
const constant = (prefix: string, name: string) => `provider.${prefix}${name[0].toUpperCase()}${name.slice(1)}`;

function renderEndpoint(provider: Provider, name: string, value: unknown, path: string): string {
  if (!Object.hasOwn(endpoints, name) || (provider === "anthropic") !== (name === "messages")) {
    throw new Error(`${path}: unexpected endpoint`);
  }
  const { operation, render, options } = endpoints[name];
  const entry = fieldsOf(value, ["operation", "capabilities", ...(options ? ["providerOptions"] : [])], path);
  if (entry.operation !== operation) throw new Error(`${path}: expected operation ${operation}`);
  const opts = options ? Object.entries(object(entry.providerOptions, `${path}.providerOptions`)).map(([key, val]) =>
    `${string(key, path)}: ${option(val, `${path}.providerOptions.${key}`)},\n`).join("") : "";
  return `${constant("Endpoint", name)}: {Operation: ${constant("Operation", operation)},\n` +
    `Capabilities: ${render(entry.capabilities, `${path}.capabilities`)},\n` +
    (options ? `ProviderOptions: map[string]provider.ModelProviderOption{\n${opts}},\n` : "") + "},\n";
}

export function renderCatalog(commit: string, provider: Provider, rows: Catalog): string {
  const cases = Object.entries(rows).filter(([, result]) => result !== null).map(([id, result]) => {
    const path = `${provider}/${id}`;
    const row = fieldsOf(result, ["provider", "modelId", "endpoints"], path);
    if (row.provider !== provider || row.modelId !== id) throw new Error(`${path}: provider or model ID mismatch`);
    const endpointValues = Object.entries(object(row.endpoints, `${path}.endpoints`)).map(([name, value]) =>
      renderEndpoint(provider, name, value, `${path}.${name}`)).join("");
    return `case ${string(id, path)}: return provider.ModelCapabilitiesResult{Provider: ${string(provider, path)}, ModelID: modelID, ` +
      `Endpoints: map[provider.ModelEndpoint]provider.EndpointCapabilities{\n${endpointValues}},\n}, true\n`;
  }).join("");
  return `// Code generated by model-capabilities.mts from vercel/ai ${commit}; DO NOT EDIT.\n\n` +
    `package ${provider}\n\nimport "github.com/grafana/ai-sdk/provider"\n\n` +
    `func lookupModelCapabilities(modelID string) (provider.ModelCapabilitiesResult, bool) {\nswitch modelID {\n${cases}\n` +
    "default: return provider.ModelCapabilitiesResult{}, false\n}\n}\n";
}

export function formatGo(source: string): string {
  return execFileSync("gofmt", { input: source, encoding: "utf8", maxBuffer: 8 * 1024 * 1024 });
}

export function checkGenerated(path: string, expected: string, committed: string) {
  if (committed !== expected) throw new Error(`${path}: stale model capabilities; run mise run generate-model-capabilities`);
}
