import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { createServer } from "node:http";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import type { Config } from "./common.mts";
import { captureMessages, messagesAPIVersion, messagesPath, messagesRecordingModel, messagesRequestForRecording } from "./gateway-messages-client.mts";
import { loadReplayFixture } from "./replay.mts";

const config: Config = { model: messagesRecordingModel, prompt: "Say hello in a short sentence.", maxRetries: 0 };

test("Messages live request projection limits the initial operation", () => {
  assert.deepEqual(messagesRequestForRecording(config), {
    model: messagesRecordingModel, messages: [{ role: "user", content: [{ type: "text", text: config.prompt }] }], max_tokens: 32, stream: true,
  });
  assert.throws(() => messagesRequestForRecording({ ...config, maxRetries: 1 }), /does not retry/);
  assert.throws(() => messagesRequestForRecording({ ...config, model: "another-model" }), /approved model/);
  assert.throws(() => messagesRequestForRecording({ ...config, operation: "generate" }), /only supports streaming/);
  assert.throws(() => messagesRequestForRecording({ ...config, prompt: "${SECRET}" }), /environment placeholders/);
  assert.throws(() => messagesRequestForRecording({ ...config, providerOptions: {} }), /unsupported Messages recording config/);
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
