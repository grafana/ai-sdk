import { readFileSync } from "node:fs";
import OpenAI from "openai";
import type { DriverInput } from "./gateway-chat-client.mts";

const { baseURL, token, request } = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const client = new OpenAI({ baseURL, apiKey: token, maxRetries: 0, timeout: 15_000 });
const stream = client.responses.stream(request as unknown as Parameters<typeof client.responses.stream>[0]);
const events: unknown[] = [];
const interim: { sequence: number; value: string }[] = [];
stream.on("event", event => events.push(event));
stream.on("response.output_text.delta", event => interim.push({ sequence: event.sequence_number, value: event.snapshot }));
stream.on("response.function_call_arguments.delta", event => interim.push({ sequence: event.sequence_number, value: event.snapshot }));
const final = await stream.finalResponse();
const tool = final.output.find(item => item.type === "function_call");
const call = tool && { call_id: tool.call_id, name: tool.name, arguments: tool.arguments };
console.log(JSON.stringify({ events, interim, final, text: final.output_text, call }));
