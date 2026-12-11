import assert from "node:assert/strict";
import { once } from "node:events";
import { readFileSync } from "node:fs";
import { createServer, type RequestListener } from "node:http";
import { join } from "node:path";
import test from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { getGlobalDispatcher, ProxyAgent, setGlobalDispatcher } from "undici";
import { captureChat, chatRequestForRecording, continueChatRequest, runChatExchanges, type DriverInput } from "./gateway-chat-client.mts";
import { loadConfig, parseConfig } from "./common.mts";
import { startReplay, replayRequestErrors } from "./replay.mts";

const config = { model: "gpt-4.1-mini", prompt: "Say hello in three words." };
const token = "local-sdk-test-token";

async function withLoopback(handler: RequestListener, check: (input: DriverInput) => Promise<void>) {
  const server = createServer(handler).listen(0, "127.0.0.1");
  await once(server, "listening");
  try {
    const address = server.address();
    assert.ok(address && typeof address !== "string");
    await check({ baseURL: `http://127.0.0.1:${address.port}/v1/`, token, request: chatRequestForRecording(config) });
  } finally {
    server.closeAllConnections();
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
  }
}

test("Chat acquisition uses only the single bounded config-driven request", () => {
  assert.deepEqual(chatRequestForRecording(config), {
    model: config.model,
    messages: [{ role: "user", content: config.prompt }],
    stream: true,
    stream_options: { include_usage: true },
    store: false,
    max_tokens: 32,
  });
  const unary = chatRequestForRecording({ ...config, operation: "generate" });
  assert.ok(!Object.hasOwn(unary, "stream") && !Object.hasOwn(unary, "stream_options"));
  assert.throws(() => chatRequestForRecording({ ...config, providerOptions: { "openai-compatible": { max_tokens: 129 } } }), /out of bounds/);
  assert.throws(() => chatRequestForRecording({ ...config, operation: "generat" as never }), /unsupported Chat recording operation/);
  assert.throws(() => chatRequestForRecording({ ...config, responseFormat: { type: "json", name: "answer", schema: null! } }), /unsupported Chat recording response format/);
  for (const malformed of ["false", "null", "[]"]) {
    const parsed = parseConfig(`model: gpt-4.1-mini\nprompt: hello\nresponseFormat: ${malformed}\n`, "local config test");
    assert.throws(() => chatRequestForRecording(parsed), /unsupported Chat recording response format/);
  }
  assert.throws(() => chatRequestForRecording({ ...config, responseFormat: { type: "json", name: "answer", schema: { description: "x".repeat(4096) } } }), /byte limit/);
  const badDescription = parseConfig("model: gpt-4.1-mini\nprompt: hello\nresponseFormat: {type: json, name: answer, description: 42, schema: {type: object}}\n", "local config test");
  assert.throws(() => chatRequestForRecording(badDescription), /unsupported Chat recording response format/);
  assert.throws(() => chatRequestForRecording({ ...config, maxRetries: 1 }), /does not retry/);
  assert.throws(() => chatRequestForRecording({ ...config, headers: {} }), /unsupported Chat recording config field/);
  assert.throws(() => chatRequestForRecording({ ...config, prompt: "${ENV_SECRET}" }), /without environment placeholders/);
  assert.throws(() => chatRequestForRecording({ ...config, prompt: "ø".repeat(513) }), /bounded plain text/);
});

test("Chat continuation uses the real historical tool call and a computed result", async () => {
  const provider = "openai-compatible";
  const name = `${provider}/recorded/tool-call-delta`;
  const dir = join(import.meta.dirname, "..", name);
  const fixture = await startReplay({ dir, provider, name });
  try {
    const config = { ...loadConfig(dir), stopWhenStepCount: 2 };
    const request = chatRequestForRecording(config);
    const capture = await captureChat({ baseURL: `${fixture.url}/v1/`, token, request }, AbortSignal.timeout(4_000));
    const [call] = capture.choices[0].tools;
    assert.ok(call.id && call.name === "get_weather");
    const continued = continueChatRequest(config, request, capture, true);
    const [assistant, tool] = continued.messages.slice(-2) as [{ tool_calls: { id: string }[] }, { tool_call_id: string; content: string }];
    assert.equal(assistant.tool_calls[0].id, call.id);
    assert.equal(tool.tool_call_id, call.id);
    assert.deepEqual(JSON.parse(tool.content).args, JSON.parse(call.arguments));
    assert.match(JSON.parse(tool.content).receipt, /^[a-f0-9]{8}$/);
    assert.equal(continued.tool_choice, "none");
    let invocations = 0;
    await assert.rejects(runChatExchanges(config, request, async () => {
      invocations++;
      return { ...capture, usage: [] };
    }), /expected one Chat usage result/);
    assert.equal(invocations, 1);
    const asyncConfig = { ...config, tools: { [call.name]: { ...config.tools![call.name], inputSchema: { $async: true, type: "number" } } } };
    invocations = 0;
    await assert.rejects(runChatExchanges(asyncConfig, request, async () => {
      invocations++;
      return capture;
    }), /async schemas are not supported/);
    assert.equal(invocations, 1);
    await fixture.close();
    assert.equal(fixture.requestCount, 1);
    assert.deepEqual(replayRequestErrors(fixture), []);
  } finally {
    await fixture.close();
  }
});

test("unary Chat retains completed choices when a later choice is unsupported", async () => {
  let requests = 0;
  await withLoopback((request, response) => {
    requests++;
    request.resume();
    response.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify({
      id: "chatcmpl-local", object: "chat.completion", created: 1, model: config.model,
      choices: [
        { index: 0, message: { role: "assistant", content: "first choice" }, finish_reason: "stop" },
        { index: 1, message: { role: "assistant", content: null, tool_calls: [{
          id: "call_local", type: "custom", custom: { name: "unsupported", input: "" },
        }] }, finish_reason: "tool_calls" },
      ],
    }));
  }, async input => {
    const capture = await captureChat({ ...input, request: chatRequestForRecording({ ...config, operation: "generate" }) }, AbortSignal.timeout(4_000));
    assert.equal(capture.completed, false);
    assert.deepEqual(capture.error, { kind: "protocol" });
    assert.deepEqual(capture.choices, [{ index: 0, text: "first choice", tools: [] }]);
    assert.deepEqual(capture.finishes, [{ index: 0, reason: "stop" }]);
  });
  assert.equal(requests, 1);
});

test("the official SDK sends one POST and reports only the HTTP status on failure", async () => {
  const requests: unknown[] = [];
  const org = process.env.OPENAI_ORG_ID;
  const project = process.env.OPENAI_PROJECT_ID;
  process.env.OPENAI_ORG_ID = "test-ambient-org";
  process.env.OPENAI_PROJECT_ID = "test-ambient-project";
  try {
    await withLoopback(async (request, response) => {
      const chunks: Buffer[] = [];
      for await (const chunk of request) chunks.push(chunk);
      requests.push({
        path: request.url, method: request.method, body: JSON.parse(Buffer.concat(chunks).toString("utf8")),
        authenticated: request.headers.authorization === `Bearer ${token}`,
        org: request.headers["openai-organization"], project: request.headers["openai-project"],
      });
      response.writeHead(503).end(`upstream diagnostics include ${token}`);
    }, async input => {
      const capture = await captureChat(input, AbortSignal.timeout(4_000));
      assert.equal(capture.completed, false);
      assert.deepEqual(capture.error, { kind: "http", status: 503 });
      assert.ok(!JSON.stringify(capture).includes(token));
      assert.deepEqual(requests, [{
        path: "/v1/chat/completions", method: "POST", body: input.request, authenticated: true, org: undefined, project: undefined,
      }]);
    });
  } finally {
    if (org === undefined) delete process.env.OPENAI_ORG_ID;
    else process.env.OPENAI_ORG_ID = org;
    if (project === undefined) delete process.env.OPENAI_PROJECT_ID;
    else process.env.OPENAI_PROJECT_ID = project;
  }
});

test("Chat execution fails closed on cancellation, non-loopback endpoints and redirects", async () => {
  const paths: (string | undefined)[] = [];
  await withLoopback((request, response) => {
    paths.push(request.url);
    request.resume();
    response.writeHead(307, { Location: "/redirected" }).end();
  }, async input => {
    assert.deepEqual((await captureChat(input, AbortSignal.abort())).error, { kind: "canceled" });
    for (const baseURL of ["https://api.openai.com/v1/", `${input.baseURL}#`, `${input.baseURL}?`, `malformed-${token}`]) {
      await assert.rejects(captureChat({ ...input, baseURL }, AbortSignal.timeout(4_000)), (error: unknown) => {
        assert.ok(error instanceof Error);
        assert.match(error.message, /requires a loopback/);
        assert.ok(!String(error).includes(token) && !("input" in error));
        return true;
      });
    }
    const original = process.env.OPENAI_CUSTOM_HEADERS;
    try {
      process.env.OPENAI_CUSTOM_HEADERS = "authorization: local-test-injected";
      await assert.rejects(captureChat(input, AbortSignal.timeout(4_000)), /does not accept ambient custom headers/);
    } finally {
      if (original === undefined) delete process.env.OPENAI_CUSTOM_HEADERS;
      else process.env.OPENAI_CUSTOM_HEADERS = original;
    }
    assert.deepEqual(paths, []);
    assert.equal((await captureChat(input, AbortSignal.timeout(4_000))).completed, false);
    assert.deepEqual(paths, ["/v1/chat/completions"]);
  });
});

test("the SDK loopback dispatch bypasses the process-wide proxy", async () => {
  let proxyRequests = 0;
  const trap = createServer((request, response) => {
    proxyRequests++;
    request.resume();
    response.writeHead(502).end();
  }).listen(0, "127.0.0.1");
  trap.on("connect", (_, socket) => {
    proxyRequests++;
    socket.end("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n");
  });
  await once(trap, "listening");
  const address = trap.address();
  assert.ok(address && typeof address !== "string");
  const previous = getGlobalDispatcher();
  const proxy = new ProxyAgent(`http://127.0.0.1:${address.port}`);
  setGlobalDispatcher(proxy);
  try {
    await withLoopback((request, response) => { request.resume(); response.writeHead(401).end(); }, async input => {
      const control = await fetch(input.baseURL, { signal: AbortSignal.timeout(1_000) });
      assert.equal(control.status, 502);
      await control.text();
      assert.ok(proxyRequests > 0, "proxy negative control was not exercised");
      const before = proxyRequests;
      assert.deepEqual((await captureChat(input, AbortSignal.timeout(4_000))).error, { kind: "http", status: 401 });
      assert.equal(proxyRequests, before);
    });
  } finally {
    setGlobalDispatcher(previous);
    await proxy.destroy();
    await new Promise<void>((resolve, reject) => trap.close(error => error ? reject(error) : resolve()));
  }
});

test("the SDK capture rejects additional choice data after stop or usage", async () => {
  const input = readFileSync(join(import.meta.dirname, "../testdata/inbound/openai-compatible/recorded/chat-text/input.chunks.txt"), "utf8");
  const events = input.trimEnd().split("\n");
  const late = events.find(event => event.includes('"content":"Hello"'));
  assert.ok(late);
  for (const offset of [events.length - 1, events.length]) {
    const invalid = [...events.slice(0, offset), late, ...events.slice(offset)];
    await withLoopback((request, response) => {
      request.resume();
      response.writeHead(200, { "content-type": "text/event-stream" })
        .end(invalid.map(event => `data: ${event}\n\n`).join("") + "data: [DONE]\n\n");
    }, async driverInput => {
      const actual = await captureChat(driverInput, AbortSignal.timeout(4_000));
      assert.equal(actual.completed, false);
      assert.deepEqual(actual.error, { kind: "protocol" });
    });
  }
});

test("canceling an active SDK exchange closes the loopback response", async () => {
  const dispatched = Promise.withResolvers<void>();
  const disconnected = Promise.withResolvers<void>();
  const controller = new AbortController();
  const watchdog = delay(2_000, undefined, { ref: false }).then(() => { throw new Error("loopback cancellation watchdog expired"); });
  await withLoopback((request, response) => {
    request.resume();
    response.on("close", () => disconnected.resolve());
    response.writeHead(200, { "content-type": "text/event-stream" }).flushHeaders();
    dispatched.resolve();
  }, async input => {
    const result = captureChat(input, controller.signal);
    await Promise.race([dispatched.promise, watchdog]);
    controller.abort();
    const capture = await Promise.race([result, watchdog]);
    assert.equal(capture.completed, false);
    assert.deepEqual(capture.error, { kind: "canceled" });
    await Promise.race([disconnected.promise, watchdog]);
  });
});
