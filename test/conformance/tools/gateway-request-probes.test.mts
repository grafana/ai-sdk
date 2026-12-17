import assert from "node:assert/strict";
import test from "node:test";
import { checkFieldProbe, checkProbeStreamTermination, nativeFieldRequests, roundTripHistory } from "./gateway-request-probes.mts";

const request = (messages: unknown[]) => ({ method: "POST", path: "/v1/chat/completions", headers: {}, body: { model: "native", messages } });

test("each SDK continuation probe keeps original history and unprojected assistant fields", () => {
  const initial = [{ role: "assistant", content: "Before the fixture" }, { role: "user", content: "Ask a tool" }];
  const oldAssistant = { role: "assistant", tool_calls: [] };
  const first = { ...oldAssistant, refusal: null, parsed: null };
  const second = { ...oldAssistant, annotations: [] };
  const tool = { role: "tool", content: "result" };
  const requests = [request(initial), request([...initial, oldAssistant, tool]), request([...initial, oldAssistant, tool, oldAssistant, tool])];
  const captures = [first, second, {}].map(message => ({ completed: true, sdk: { result: { choices: [{ message }] } } }));
  assert.deepEqual(roundTripHistory("chat", captures, requests, initial, "alias"), [
    { name: "exchange-2", index: 1, request: { model: "alias", messages: [...initial, first, tool] } },
    { name: "exchange-3", index: 2, request: { model: "alias", messages: [...initial, first, tool, second, tool] } },
  ]);
});

test("request probes reject changed outcomes for named failures", () => {
  const chat = nativeFieldRequests("chat", "alias", "native");
  const rejected = chat.find(field => field.name === "history.developer");
  assert.ok(rejected);
  assert.deepEqual(rejected.expectation, { rejected: true, issue: 1331 });
  const invalidChat = { status: 400, errorBody: { error: { type: "invalid_request_error", message: "invalid or unsupported request", param: null, code: "invalid_request" } } };
  assert.doesNotThrow(() => checkFieldProbe("chat", rejected.expectation, invalidChat, []));
  assert.throws(() => checkFieldProbe("chat", rejected.expectation, { status: 200 }, [request([])]), /expected rejection/);
  assert.throws(() => checkFieldProbe("chat", rejected.expectation, invalidChat, [request([])]), /reached native replay/);
  assert.throws(() => checkFieldProbe("chat", rejected.expectation, { status: 400, errorBody: "invalid route" }, []), /invalid request envelope/);

  const messages = nativeFieldRequests("messages", "alias", "native");
  const dropped = messages.find(field => field.name === "settings.cache_control");
  assert.ok(dropped && !dropped.expectation.rejected);
  const observed = { method: "POST", path: "/v1/messages", headers: {}, body: dropped.expectation.native };
  assert.doesNotThrow(() => checkFieldProbe("messages", dropped.expectation, { status: 200 }, [observed]));
  assert.throws(() => checkFieldProbe("messages", dropped.expectation, { status: 500 }, [observed]), /expected the field probe to be served/);
  assert.throws(() => checkFieldProbe("messages", dropped.expectation, { status: 200 }, [
    { ...observed, body: { ...observed.body, cache_control: dropped.request.cache_control } },
  ]), /native field mapping differs/);
});

test("a streaming probe cannot pass with a 200 error stream or no terminator", () => {
  const valid = Buffer.from('data: {"choices":[]}\n\ndata: [DONE]\n\n');
  assert.doesNotThrow(() => checkProbeStreamTermination("chat", "text/event-stream", valid));
  assert.throws(() => checkProbeStreamTermination("chat", "text/event-stream", Buffer.from('data: {"choices":[]}\n\n')), /terminal Chat/);
  assert.throws(() => checkProbeStreamTermination("chat", "text/event-stream", Buffer.from('data: {"error":{}}\n\ndata: [DONE]\n\n')), /error event/);
  const messages = Buffer.from('event: message_start\ndata: {"type":"message_start"}\n\nevent: message_stop\ndata: {"type":"message_stop"}\n\n');
  assert.doesNotThrow(() => checkProbeStreamTermination("messages", "text/event-stream", messages));
  assert.throws(() => checkProbeStreamTermination("messages", "application/json", messages), /expected an SSE response/);
});

test("a native field probe does not compare the replay response", () => {
  const format = nativeFieldRequests("chat", "alias", "native").find(field => field.name === "settings.response_format");
  assert.ok(format && !format.expectation.rejected);
  const expectation = format.expectation;
  assert.doesNotThrow(() => checkFieldProbe("chat", expectation, { status: 502 }, [{ ...request([]), body: expectation.native }]));
});
