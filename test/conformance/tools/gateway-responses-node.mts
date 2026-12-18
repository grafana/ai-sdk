import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { DriverInput } from "./gateway-chat-client.mts";
import { responsesTLSAgent } from "./gateway-responses-tls.mts";
import { captureResponsesWire } from "./gateway-responses-wire.mts";

const { baseURL, token, request, certificate } = JSON.parse(readFileSync(0, "utf8")) as DriverInput & { certificate: string };
const base = new URL(baseURL);
assert.ok(base.protocol === "https:" && base.hostname === "127.0.0.1" && base.port && !base.username && !base.password &&
  !/[?#]/.test(baseURL) && token.trim(), "Responses driver requires an HTTPS loopback URL and synthetic token");
const dispatcher = responsesTLSAgent(readFileSync(certificate));
try {
  const controller = new AbortController();
  let wire: ReturnType<typeof captureResponsesWire> | undefined;
  const client = new OpenAI({
    baseURL, apiKey: token, maxRetries: 0, timeout: 15_000,
    fetch: async (input, init) => {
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
  const interim: { sequence: number; value: string }[] = [];
  stream.on("event", event => events.push(event));
  stream.on("response.output_text.delta", event => interim.push({ sequence: event.sequence_number, value: event.snapshot }));
  stream.on("response.function_call_arguments.delta", event => interim.push({ sequence: event.sequence_number, value: event.snapshot }));
  const final = await stream.finalResponse().catch(async error => {
    if (controller.signal.aborted) await wire;
    throw error;
  });
  const tool = final.output.find(item => item.type === "function_call");
  const call = tool && { call_id: tool.call_id, name: tool.name, arguments: tool.arguments };
  if (!wire) throw new Error("Responses SDK did not receive an HTTP response");
  console.log(JSON.stringify({ events, wire: await wire, interim, final, text: final.output_text, call }));
} finally {
  await dispatcher.destroy();
}
