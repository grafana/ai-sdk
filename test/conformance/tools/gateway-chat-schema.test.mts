import assert from "node:assert/strict";
import { resolve } from "node:path";
import test from "node:test";
import { chatSchemaErrors } from "./gateway-chat-schema.mts";
import { discoverChatCases, loadChatCase } from "./gateway-inbound-scenarios.mts";
import { officialClientPin, officialStreamValues } from "./official-profile.mts";

const cases = discoverChatCases(resolve(import.meta.dirname, "../testdata/inbound"));
const fixture = (name: string) => {
  const tc = cases.find(tc => tc.name.endsWith(`/${name}`));
  assert.ok(tc);
  return loadChatCase(tc, officialClientPin("openai")).fixture.responses[0];
};
const capture = (body: Buffer | string, contentType: string, status = 200) => ({
  wire: { body: Buffer.from(body).toString("base64"), status, contentType },
});

test("Chat validates every SSE data event and requires the terminating sentinel", () => {
  const done = "data: [DONE]\n\n";
  const body = Buffer.concat([fixture("chat-text"), Buffer.from(done)]);
  const mime = "text/event-stream; charset=utf-8";
  assert.deepEqual(chatSchemaErrors(capture(body, mime), true), []);
  const values = officialStreamValues(body);
  const multiline = values.map(value => `data:{\r\ndata:${JSON.stringify(value).slice(1)}\r\n\r\n`).join("");
  assert.deepEqual(chatSchemaErrors(capture(multiline + "data:[DONE]\r\n\r\n", mime), true), []);
  Object.assign(values[1] as object, { created: "invalid" });
  Object.assign(values[2] as object, { object: "invalid" });
  const sse = values.map(value => `data: ${JSON.stringify(value)}\n\n`).join("");
  assert.deepEqual(chatSchemaErrors(capture(sse + done, mime), true), [
    "event[1]/created: must be integer", "event[2]/object: must be equal to constant",
  ]);
  assert.throws(() => chatSchemaErrors(capture(sse + done + "data: {}\n\n", mime), true), /terminal Chat SSE sentinel/);
  assert.throws(() => chatSchemaErrors(capture(sse + done.trimEnd() + "\n", mime), true), /terminal Chat SSE sentinel/);
  assert.throws(() => chatSchemaErrors(capture(body, "application/json"), true), /media type/);
});

test("Chat validates unary results and documented JSON errors", () => {
  const mime = "application/json";
  const body = fixture("chat-unary-history");
  assert.deepEqual(chatSchemaErrors(capture(body, mime), false), []);
  const value = JSON.parse(body.toString());
  delete value.choices[0].message;
  assert.deepEqual(chatSchemaErrors(capture(JSON.stringify(value), mime), false), [
    "response/choices/0: must have required property 'message'",
  ]);
  for (const status of [400, 429, 503]) {
    assert.deepEqual(chatSchemaErrors(capture("{}", mime, status), false), [`HTTP ${status}: must have required property 'error'`]);
  }
  assert.throws(() => chatSchemaErrors(capture(body, mime, 201), false), /unexpected successful Chat response status/);
});
