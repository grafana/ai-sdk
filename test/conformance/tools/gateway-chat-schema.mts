import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import Ajv2020 from "ajv/dist/2020.js";
import { z } from "zod";
import { officialResponseLimit } from "./official-profile.mts";

const document = JSON.parse(readFileSync(new URL("./schemas/openai-chat.json", import.meta.url), "utf8"));
const ajv = new Ajv2020({ strict: false, allErrors: true, validateFormats: false });
const compile = (name: string) => ajv.compile({ ...document, $ref: `#/components/schemas/${name}` });
const request = compile("CreateChatCompletionRequest");
const chunk = compile("CreateChatCompletionStreamResponse");
const completion = compile("CreateChatCompletionResponse");
const errorResponse = compile("ErrorResponse");
const errorStatuses = new Set([400, 401, 404, 429, 500, 503]);
const wireCapture = z.object({ wire: z.object({ status: z.number().int().min(100).max(599), contentType: z.string(), body: z.string() }) });

export function checkPublishedChatRequest(body: unknown) {
  assert.ok(request(body), ajv.errorsText(request.errors));
}

function chatSSEValues(text: string): unknown[] {
  const events: string[] = [];
  let data: string[] = [];
  for (const line of text.replace(/(?:\r\n|\r|\n)$/, "").split(/\r\n|\r|\n/)) {
    if (!line && data.length) {
      events.push(data.join("\n"));
      data = [];
    } else if (line === "data" || line.startsWith("data:")) data.push(line.slice(5).replace(/^ /, ""));
  }
  assert.ok(!data.length && events.length >= 2 && events.indexOf("[DONE]") === events.length - 1, "expected one literal terminal Chat SSE sentinel");
  return events.slice(0, -1).map(value => JSON.parse(value));
}

export function chatSchemaErrors(raw: unknown, streaming: boolean): string[] {
  const { wire } = wireCapture.parse(raw);
  const body = Buffer.from(wire.body, "base64");
  assert.ok(body.length <= officialResponseLimit, "Chat response exceeded the capture limit");
  const mime = wire.contentType.split(";", 1)[0].trim().toLowerCase();
  const text = () => new TextDecoder("utf-8", { fatal: true }).decode(body);
  const errors = (validator: typeof chunk, value: unknown, where: string) => validator(value) ? [] :
    (validator.errors ?? []).map(error => `${where}${error.instancePath}: ${error.message}`);
  if (wire.status < 200 || wire.status >= 300) {
    return mime === "application/json" && errorStatuses.has(wire.status) ? errors(errorResponse, JSON.parse(text()), `HTTP ${wire.status}`) : [];
  }
  assert.equal(wire.status, 200, "unexpected successful Chat response status");
  assert.equal(mime, streaming ? "text/event-stream" : "application/json", "unexpected Chat response media type");
  return streaming ? chatSSEValues(text()).flatMap((value, i) => errors(chunk, value, `event[${i}]`))
    : errors(completion, JSON.parse(text()), "response");
}
