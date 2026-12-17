import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import Ajv2020 from "ajv/dist/2020.js";
import { z } from "zod";
import { officialResponseLimit, officialStreamValues } from "./official-profile.mts";

const document = JSON.parse(readFileSync(new URL("./schemas/openai-chat.json", import.meta.url), "utf8"));
const ajv = new Ajv2020({ strict: false, allErrors: true, validateFormats: false });
const compile = (name: string) => ajv.compile({ ...document, $ref: `#/components/schemas/${name}` });
const chunk = compile("CreateChatCompletionStreamResponse");
const completion = compile("CreateChatCompletionResponse");
const errorResponse = compile("ErrorResponse");
const errorStatuses = new Set([400, 401, 404, 500]);
const wireCapture = z.object({ wire: z.object({ status: z.number().int().min(100).max(599), contentType: z.string(), body: z.string() }) });

export function chatSchemaErrors(raw: unknown, streaming: boolean): string[] {
  const { wire } = wireCapture.parse(raw);
  const body = Buffer.from(wire.body, "base64");
  assert.ok(body.length <= officialResponseLimit, "Chat response exceeded the capture limit");
  const mime = wire.contentType.split(";", 1)[0].trim().toLowerCase();
  const json = () => JSON.parse(new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(body));
  const errors = (validator: typeof chunk, value: unknown, where: string) => validator(value) ? [] :
    (validator.errors ?? []).map(error => `${where}${error.instancePath}: ${error.message}`);
  if (wire.status !== 200) {
    return mime === "application/json" && errorStatuses.has(wire.status) ? errors(errorResponse, json(), `HTTP ${wire.status}`) : [];
  }
  assert.equal(mime, streaming ? "text/event-stream" : "application/json", "unexpected Chat response media type");
  return streaming ? officialStreamValues(body).flatMap((value, i) => errors(chunk, value, `event[${i}]`))
    : errors(completion, json(), "response");
}
