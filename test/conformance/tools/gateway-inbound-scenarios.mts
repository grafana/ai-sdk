import assert from "node:assert/strict";
import type { IncomingHttpHeaders } from "node:http";
import type { RequestSnapshot } from "./common.mts";
import { fixtureResponse, type ReplayFixture } from "./replay.mts";
import type { PreparedNativeBackend } from "./gateway-inbound-native.mts";
import { chatPlatformScenarios } from "./gateway-chat-platform.mts";
import { chatProtocolScenarios } from "./gateway-chat-protocol.mts";

export interface DriverInput {
  baseURL: string;
  token: string;
  model: string;
  prompt: string;
  scenario: string;
  backendKey: string;
  hostOrigin: string;
  disconnectURL?: string;
  attemptsURL?: string;
  catalogKey?: string;
}

export interface ChatCapture {
  text: string;
  finishes: string[];
  choices: number;
  usage: number[];
  completed: boolean;
  error?: string;
}

export type InboundScenario = {
  id: string;
  inboundAPI: string;
  nativeBackend: string;
  provider: string;
  host: "platform-test-host";
  source: "synthetic";
  model: string;
  alias: string;
  prompt: string;
  drivers: readonly ("openai-go" | "openai-node")[];
  topology?: "self-hosted" | "cloud";
  catalog?: boolean;
  checkRequests: (requests: RequestSnapshot[], native?: unknown) => void;
  checkOutcome: (capture: unknown) => void;
} & ({
  fixture: () => ReplayFixture;
  checkHeaders: (headers: IncomingHttpHeaders, key: string) => void;
  prepareBackend?: never;
} | {
  prepareBackend: (key: string, catalogKey?: string) => Promise<PreparedNativeBackend>;
});

const model = "gpt-4.1";
const prompt = "hello";

function responsesStream(): ReplayFixture {
  const message = {
    id: "msg_test", type: "message", role: "assistant", status: "completed",
    content: [{ type: "output_text", text: "hello", annotations: [], logprobs: [] }],
  };
  const response = { id: "resp_test", object: "response", model, created_at: 1 };
  const events = [
    { type: "response.created", response: { ...response, status: "in_progress", output: [] } },
    { type: "response.output_item.added", output_index: 0, item: { ...message, content: [] } },
    { type: "response.output_text.delta", output_index: 0, item_id: message.id, content_index: 0, delta: "hello", logprobs: [] },
    { type: "response.output_item.done", output_index: 0, item: message },
    { type: "response.completed", response: {
      ...response, status: "completed", output: [message],
      usage: { input_tokens: 3, output_tokens: 2, total_tokens: 5 },
    } },
  ];
  const lines = events.map((event, sequence_number) => JSON.stringify({ ...event, sequence_number })).join("\n");
  return { responses: [fixtureResponse(Buffer.from(lines), "openai", "synthetic chat-text-stream")], unary: false };
}

export const chatTextStream = {
  id: "chat-text-stream",
  inboundAPI: "openai-chat-completions",
  nativeBackend: "openai-responses",
  provider: "openai",
  host: "platform-test-host",
  source: "synthetic",
  model,
  alias: "chat",
  prompt,
  drivers: ["openai-go", "openai-node"],
  fixture: responsesStream,
  checkHeaders(headers, key) {
    assert.ok(headers.authorization === `Bearer ${key}`, "native request did not use the backend bearer credential");
  },
  checkRequests(requests) {
    assert.equal(requests.length, 1, "native request count");
    const [{ method, path, body }] = requests;
    assert.equal(method, "POST", "native method");
    assert.equal(path, "/v1/responses", "native path");
    const request = body as Record<string, unknown>;
    assert.equal(request.model, model, "resolved native model");
    assert.equal(request.stream, true, "native streaming flag");
    assert.equal(request.store, false, "native storage flag");
    assert.deepEqual(request.input, [{ role: "user", content: [{ type: "input_text", text: prompt }] }], "translated native input");
  },
  checkOutcome(capture) {
    const { text, finishes, usage, choices, completed, error } = capture as ChatCapture;
    assert.ok(!error, error);
    assert.equal(completed, true, "SDK completed iteration without error");
    assert.equal(choices, 1, "SDK choice count");
    assert.equal(text, "hello", "assembled SDK text");
    assert.deepEqual(finishes, ["stop"], "SDK terminal reason and count");
    assert.deepEqual(usage, [5], "SDK usage-only chunk totals");
  },
} satisfies InboundScenario;

export const inboundScenarios: readonly InboundScenario[] = [chatTextStream, ...chatProtocolScenarios, ...chatPlatformScenarios];
