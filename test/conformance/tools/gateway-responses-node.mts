import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { DriverInput } from "./gateway-chat-client.mts";
import { responsesTLSAgent } from "./gateway-responses-tls.mts";
import { captureResponsesWire } from "./gateway-responses-wire.mts";
import type { ResponsesCapture } from "./gateway-responses-observation.mts";
import { captureResponsesTermination, type TerminationMode } from "./gateway-responses-termination-node.mts";

const { baseURL, token, request, certificate, termination } = JSON.parse(readFileSync(0, "utf8")) as DriverInput & { certificate: string; termination?: TerminationMode };
const base = new URL(baseURL);
assert.ok(base.protocol === "https:" && base.hostname === "127.0.0.1" && base.port && !base.username && !base.password &&
  !/[?#]/.test(baseURL) && token.trim(), "Responses driver requires an HTTPS loopback URL and synthetic token");
const dispatcher = responsesTLSAgent(readFileSync(certificate));
async function captureSuccess() {
  const controller = new AbortController();
  let wire: ReturnType<typeof captureResponsesWire> | undefined;
  let sentRequest: unknown;
  const client = new OpenAI({
    baseURL, apiKey: token, maxRetries: 0, timeout: 15_000,
    fetch: async (input, init) => {
      assert.ok(sentRequest === undefined && typeof init?.body === "string", "Responses driver requires one outbound JSON request");
      sentRequest = JSON.parse(init.body);
      const options = { ...init, dispatcher, redirect: "error" as const };
      const response = await fetch(input, options);
      if (response.ok) {
        wire = captureResponsesWire(response.clone());
        void wire.catch(error => controller.abort(error));
      }
      return response;
    },
  });
  const stream = client.responses.stream(request as unknown as Parameters<typeof client.responses.stream>[0], { signal: controller.signal });
  const events: unknown[] = [];
  const interim: ResponsesCapture["interim"] = [];
  function captureDelta(event: {
    type: ResponsesCapture["interim"][number]["type"]; sequence_number: number; output_index: number; item_id: string;
  }, value: string, partIndex?: number) {
    interim.push({
      type: event.type, sequence: event.sequence_number, outputIndex: event.output_index, itemID: event.item_id,
      ...(partIndex !== undefined && { partIndex }), value,
    });
  }
  stream.on("event", event => events.push(event));
  stream.on("response.output_text.delta", event => captureDelta(event, event.snapshot, event.content_index));
  stream.on("response.function_call_arguments.delta", event => captureDelta(event, event.snapshot));
  stream.on("response.reasoning_summary_text.delta", event => captureDelta(event, event.delta, event.summary_index));
  const final = await stream.finalResponse().catch(async error => {
    if (controller.signal.aborted) await wire;
    throw error;
  });
  const calls = final.output.filter(item => item.type === "function_call").map(({ call_id, name, arguments: args }) => ({ call_id, name, arguments: args }));
  if (!wire) throw new Error("Responses SDK did not receive an HTTP response");
  return { events, wire: await wire, interim, final, text: final.output_text, calls, sentRequest };
}

try {
  const capture = termination
    ? await captureResponsesTermination({ baseURL, token, request }, dispatcher, termination)
    : await captureSuccess();
  console.log(JSON.stringify(capture));
} finally {
  await dispatcher.destroy();
}
