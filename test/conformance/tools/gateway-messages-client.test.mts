import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { createServer } from "node:http";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import type { Config } from "./common.mts";
import { captureMessages, messagesAPIVersion, messagesPath, messagesRecordingModel, messagesRequestForRecording } from "./gateway-messages-client.mts";
import { loadConfig } from "./common.mts";
import { runMessagesExchanges } from "./gateway-messages-continuation.mts";
import { checkMountedMessagesRequests } from "./gateway-messages-fixtures.mts";
import { loadReplayFixture, replayRequestErrors, startReplayServer } from "./replay.mts";

const config: Config = { model: messagesRecordingModel, prompt: "Say hello in a short sentence.", maxRetries: 0 };

test("Messages live request projection limits the initial operation", () => {
  assert.deepEqual(messagesRequestForRecording(config), {
    model: messagesRecordingModel, messages: [{ role: "user", content: [{ type: "text", text: config.prompt }] }], max_tokens: 32, stream: true,
  });
  assert.throws(() => messagesRequestForRecording({ ...config, maxRetries: 1 }), /does not retry/);
  assert.throws(() => messagesRequestForRecording({ ...config, model: "another-model" }), /approved model/);
  assert.equal(messagesRequestForRecording({ ...config, operation: "generate" }).stream, undefined);
  assert.throws(() => messagesRequestForRecording({ ...config, prompt: "${SECRET}" }), /environment placeholders/);
  assert.throws(() => messagesRequestForRecording({ ...config, providerOptions: {} }), /unsupported Messages recording config/);
  const ordinary = messagesRequestForRecording({ model: messagesRecordingModel, messages: [{ role: "user", content: config.prompt! }] });
  assert.deepEqual(ordinary, { ...messagesRequestForRecording(config), messages: [{ role: "user", content: config.prompt }] });
});

test("Messages config retains string versus explicit blocks and ordered unary history", () => {
  const request = messagesRequestForRecording({ model: messagesRecordingModel, operation: "generate", system: "Use the conversation history.",
    messages: [{ role: "user", content: "A public first turn" }, { role: "assistant", content: [{ type: "text", text: "Prior answer  \n" }] },
      { role: "user", content: "A public follow-up" }],
  });
  assert.deepEqual(request, {
    model: messagesRecordingModel, max_tokens: 96, system: [{ type: "text", text: "Use the conversation history." }],
    messages: [{ role: "user", content: "A public first turn" }, { role: "assistant", content: [{ type: "text", text: "Prior answer  \n" }] },
      { role: "user", content: "A public follow-up" }],
  });
  const acquired = { method: "POST", path: messagesPath, headers: {}, body: request };
  const mounted = { ...acquired, body: { ...request, messages: request.messages.map(message => typeof message.content === "string"
    ? { ...message, content: [{ type: "text", text: message.content }] } : message) } };
  assert.deepEqual(checkMountedMessagesRequests([mounted], acquired), [
    { exchange: 1, message: 0, wire: "string-to-text-block" }, { exchange: 1, message: 2, wire: "string-to-text-block" },
  ]);
  assert.equal(acquired.body.messages[0].content, "A public first turn");
  assert.throws(() => checkMountedMessagesRequests([{ ...mounted, body: { ...mounted.body, messages: [...mounted.body.messages].reverse() } }], acquired),
    /native request differs/);
  assert.throws(() => checkMountedMessagesRequests([{ ...mounted, body: { ...mounted.body, max_tokens: 97 } }], acquired), /native request differs/);
  const wrongText = { ...mounted.body, messages: [{ role: "user", content: [{ type: "text", text: "Changed" }] }, ...mounted.body.messages.slice(1)] };
  assert.throws(() => checkMountedMessagesRequests([{ ...mounted, body: wrongText }], acquired), /native request differs/);
});

test("Messages test-only loopback consumes an existing numbered tool capture and binds the SDK's actual ID", async t => {
  const dir = join(import.meta.dirname, "..", "anthropic", "recorded", "tool-call");
  const fixture = loadReplayFixture({ dir, name: "anthropic/recorded/tool-call", provider: "anthropic" });
  const config = { ...loadConfig(dir), model: messagesRecordingModel };
  const request = messagesRequestForRecording(config);
  const token = `loopback-${randomUUID()}`;
  const replay = await startReplayServer("anthropic", undefined, req => {
    assert.ok(req.headers.authorization === `Bearer ${token}`);
    assert.equal(req.headers["anthropic-version"], messagesAPIVersion);
  });
  const session = replay.activate("test-only Messages continuation", fixture);
  try {
    const captures = await runMessagesExchanges(config, request, body => captureMessages({ baseURL: replay.url, request: body, token }, t.signal));
    assert.ok(Array.isArray(captures));
    assert.equal(captures.length, 2);
    const call = (captures[0] as Awaited<ReturnType<typeof captureMessages>>).message?.content.find(block => block.type === "tool_use");
    assert.ok(call && "id" in call);
    const history = (session.requests[1].body as { messages: { content: { type: string; tool_use_id?: string; id?: string }[] }[] }).messages;
    assert.equal(history.at(-2)?.content[0].id, call.id);
    assert.equal(history.at(-1)?.content[0].tool_use_id, call.id);
    assert.deepEqual(session.requests[0].body, request);
  } finally {
    await replay.close();
  }
  assert.deepEqual(replayRequestErrors(session), []);
  assert.deepEqual(replay.stray, []);
});

test("Messages SDK sends the explicit API version to the loopback boundary only", async t => {
  const dir = join(import.meta.dirname, "..", "anthropic", "recorded", "simple-text");
  const fixture = loadReplayFixture({ dir, name: "anthropic/recorded/simple-text", provider: "anthropic" });
  const request = JSON.parse(readFileSync(join(dir, "expected-requests.jsonl"), "utf8").trim()).body;
  const token = `test-${randomUUID()}`;
  let calls = 0;
  let redirected = 0;
  let redirect = false;
  let received: unknown;
  const server = createServer(async (req, res) => {
    if (req.url !== messagesPath) {
      redirected++;
      return res.writeHead(404).end();
    }
    calls++;
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    received = {
      method: req.method, body: JSON.parse(Buffer.concat(chunks).toString("utf8")), version: req.headers["anthropic-version"],
      bearer: req.headers.authorization === `Bearer ${token}`, key: Object.hasOwn(req.headers, "x-api-key"), beta: Object.hasOwn(req.headers, "anthropic-beta"),
    };
    if (redirect) return res.writeHead(307, { location: "/unapproved-route" }).end();
    res.writeHead(200, { "content-type": "text/event-stream" }).end(fixture.responses[0]);
  });
  await new Promise<void>(resolve => server.listen(0, "127.0.0.1", resolve));
  try {
    const addr = server.address();
    assert.ok(addr && typeof addr === "object");
    const baseURL = `http://127.0.0.1:${addr.port}`;
    const capture = await captureMessages({ baseURL, token, request }, t.signal);
    assert.equal(capture.completed, true);
    assert.equal(capture.events.at(-1)?.type, "message_stop");
    assert.deepEqual(received, { method: "POST", body: request, version: messagesAPIVersion, bearer: true, key: false, beta: false });
    assert.ok(!JSON.stringify(capture).includes(token), "capture contains a synthetic credential");
    redirect = true;
    assert.equal((await captureMessages({ baseURL, token, request }, t.signal)).completed, false);
    assert.equal(calls, 2, "one request per invocation; no retry");
    assert.equal(redirected, 0, "no alternate request after redirect");
    await assert.rejects(captureMessages({ baseURL: "https://api.anthropic.com", token, request }, t.signal), /requires a loopback/);
    assert.equal(calls, 2);
  } finally {
    server.closeAllConnections();
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
  }
});
