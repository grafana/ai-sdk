import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { DriverInput } from "./gateway-chat-client.mts";
import { captureResponsesWire } from "./gateway-responses-wire.mts";

const { baseURL, token, request } = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const controller = new AbortController();
let wire: ReturnType<typeof captureResponsesWire> | undefined;
const client = new OpenAI({
  baseURL, apiKey: token, maxRetries: 0, timeout: 15_000,
  fetch: async (input, init) => {
    const response = await fetch(input, { ...init, redirect: "error" });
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
