import assert from "node:assert/strict";
import { createServer, type IncomingMessage } from "node:http";
import https from "node:https";
import { PassThrough } from "node:stream";
import { once } from "node:events";
import fs from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { captureBedrockFixture, replayBedrockFixture } from "./bedrock-framing.mts";
import { fixtureResponse } from "./replay.mts";
import { captureChat, chatRequestForRecording, runChatExchanges } from "./gateway-chat-client.mts";
import { acquisitionFiles, officialProfile, officialStreamValues, openAIChat } from "./official-profile.mts";
import {
  acquireOfficialCase,
  commitRecording,
  compatibleRecordingEndpoint,
  makeBedrockFetchTap,
  normalizeRecordingValue,
  readOfficialConfig,
  recordTestCase,
  resolveRecordingPlaceholders,
  relayOfficialStream,
  startRecordingProxy,
} from "./record.mts";

test("recording placeholders", async t => {
  await t.test("resolves embedded values and normalizes snapshots", () => {
    const previous = process.env.RECORD_TEST_BUCKET;
    process.env.RECORD_TEST_BUCKET = "real-bucket";
    try {
      const resolved = resolveRecordingPlaceholders({
        url: "s3://${RECORD_TEST_BUCKET}/fixture.png",
      });
      assert.deepEqual(resolved.value, {
        url: "s3://real-bucket/fixture.png",
      });
      assert.deepEqual(
        normalizeRecordingValue(
          { uri: "s3://real-bucket/fixture.png" },
          resolved.replacements,
        ),
        { uri: "s3://${RECORD_TEST_BUCKET}/fixture.png" },
      );
    } finally {
      if (previous === undefined) delete process.env.RECORD_TEST_BUCKET;
      else process.env.RECORD_TEST_BUCKET = previous;
    }
  });

  await t.test("rejects missing values", () => {
    const previous = process.env.RECORD_TEST_MISSING;
    delete process.env.RECORD_TEST_MISSING;
    try {
      assert.throws(
        () => resolveRecordingPlaceholders("${RECORD_TEST_MISSING}"),
        /Missing recording environment variable/,
      );
    } finally {
      if (previous !== undefined) process.env.RECORD_TEST_MISSING = previous;
    }
  });
});

test("commitRecording", async t => {
  await t.test("replaces generated files and removes stale numbered inputs", () => {
    const dir = mkdtempSync(join(tmpdir(), "recording-test-"));
    try {
      writeFileSync(join(dir, "input-1.chunks.txt"), "old-1");
      writeFileSync(join(dir, "input-2.chunks.txt"), "old-2");
      writeFileSync(join(dir, "expected.jsonl"), "old-output");
      writeFileSync(join(dir, "expected-requests.jsonl"), "old-request");

      commitRecording(dir, stageDir => {
        writeFileSync(join(stageDir, "input.chunks.txt"), "new-input");
        writeFileSync(join(stageDir, "expected.jsonl"), "new-output");
        writeFileSync(join(stageDir, "expected-requests.jsonl"), "new-request");
      });

      assert.equal(readFileSync(join(dir, "input.chunks.txt"), "utf8"), "new-input");
      assert.equal(readFileSync(join(dir, "expected.jsonl"), "utf8"), "new-output");
      assert.equal(
        readFileSync(join(dir, "expected-requests.jsonl"), "utf8"),
        "new-request",
      );
      assert.equal(existsSync(join(dir, "input-1.chunks.txt")), false);
      assert.equal(existsSync(join(dir, "input-2.chunks.txt")), false);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  await t.test("rejects incomplete staged fixture families", () => {
    const dir = mkdtempSync(join(tmpdir(), "recording-test-"));
    try {
      writeFileSync(join(dir, "input.chunks.txt"), "old-input");
      writeFileSync(join(dir, "expected.jsonl"), "old-output");
      writeFileSync(join(dir, "expected-requests.jsonl"), "old-request");

      assert.throws(
        () => commitRecording(dir, stageDir => {
          writeFileSync(join(stageDir, "input-1.chunks.txt"), "new-1");
          writeFileSync(join(stageDir, "input-2.chunks.txt"), "new-2");
          writeFileSync(join(stageDir, "input-3.chunks.txt"), "new-3");
        }),
        /complete fixture set/,
      );

      assert.equal(readFileSync(join(dir, "input.chunks.txt"), "utf8"), "old-input");
      assert.equal(readFileSync(join(dir, "expected.jsonl"), "utf8"), "old-output");
      assert.equal(
        readFileSync(join(dir, "expected-requests.jsonl"), "utf8"),
        "old-request",
      );
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  await t.test("preserves existing files when staging fails", () => {
    const dir = mkdtempSync(join(tmpdir(), "recording-test-"));
    try {
      writeFileSync(join(dir, "input.chunks.txt"), "old-input");
      writeFileSync(join(dir, "expected.jsonl"), "old-output");
      writeFileSync(join(dir, "expected-requests.jsonl"), "old-request");

      assert.throws(
        () => commitRecording(dir, () => {
          throw new Error("staging failed");
        }),
        /staging failed/,
      );

      assert.equal(readFileSync(join(dir, "input.chunks.txt"), "utf8"), "old-input");
      assert.equal(readFileSync(join(dir, "expected.jsonl"), "utf8"), "old-output");
      assert.equal(
        readFileSync(join(dir, "expected-requests.jsonl"), "utf8"),
        "old-request",
      );
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});

test("post-publication staging cleanup failure does not report a failed replacement", t => {
  const imported = join(import.meta.dirname, "..", "openai-compatible", "recorded", "simple-text");
  const dir = mkdtempSync(join(tmpdir(), "offline-record-cleanup-test-"));
  const remove = fs.rmSync;
  const cleanup = t.mock.method(fs, "rmSync", (...[path, options]: Parameters<typeof remove>) => {
    if (String(path).startsWith(join(dir, ".recording-"))) throw new Error("injected staging cleanup failure");
    return remove(path, options);
  });
  const warning = t.mock.method(console, "warn", () => {});
  syncBuiltinESMExports();
  try {
    const files = ["input.chunks.txt", "expected.jsonl", "expected-requests.jsonl"];
    commitRecording(dir, stageDir => {
      for (const name of files) writeFileSync(join(stageDir, name), readFileSync(join(imported, name)));
    });
    for (const name of files) assert.deepEqual(readFileSync(join(dir, name)), readFileSync(join(imported, name)));
    assert.match(String(warning.mock.calls[0]?.arguments[0]), /staging cleanup failed/);
  } finally {
    cleanup.mock.restore();
    syncBuiltinESMExports();
    rmSync(dir, { force: true, recursive: true });
  }
});

test("official relay waits for EOF and requires one terminal sentinel", { timeout: 5_000 }, async t => {
  const inputPath = join(import.meta.dirname, "..", "openai-compatible", "recorded", "simple-text", "input.chunks.txt");
  const input = readFileSync(inputPath);
  for (const [name, end, accepted, padded] of [
    ["single terminal", "data: [DONE]\n\n", true, false],
    ["padded JSON data", "data: [DONE]\n\n", true, true],
    ["duplicate terminal without optional space", "data:[DONE]\n\ndata: [DONE]\n\n", false, false],
    ["duplicate terminal with a leading byte-order mark", "\uFEFFdata: [DONE]\n\ndata: [DONE]\n\n", false, false],
    ["duplicate terminal", "data: [DONE]\n\ndata: [DONE]\n\n", false, false],
  ] as const) {
    await t.test(name, async () => {
      const payload = padded ? Buffer.from(input.toString("utf8").replace(/[^\n]+/g, line => ` ${line} \t`)) : input;
      const wire = Buffer.concat([fixtureResponse(payload, "openai-compatible", inputPath), Buffer.from(end)]);
      const sent = Promise.withResolvers<void>();
      const finish = Promise.withResolvers<void>();
      const captures: Buffer[] = [];
      const failures: string[] = [];
      const server = createServer((_req, res) => {
        const upstream = Object.assign(new PassThrough(), { complete: false });
        relayOfficialStream(upstream as unknown as IncomingMessage, res, body => captures.push(body), error => failures.push(error));
        upstream.write(wire);
        sent.resolve();
        void finish.promise.then(() => { upstream.complete = true; upstream.end(); });
      }).listen(0, "127.0.0.1");
      await once(server, "listening");
      try {
        const address = server.address();
        assert.ok(address && typeof address !== "string");
        const consumed = fetch(`http://127.0.0.1:${address.port}`).then(result => result.arrayBuffer());
        await sent.promise;
        assert.deepEqual(captures, []);
        finish.resolve();
        if (accepted) {
          assert.deepEqual(Buffer.from(await consumed), wire);
          assert.deepEqual(captures, [wire]);
          assert.deepEqual(failures, []);
        } else {
          await assert.rejects(consumed);
          assert.deepEqual(captures, []);
          assert.deepEqual(failures, ["official Chat stream did not complete native SSE capture"]);
        }
      } finally {
        finish.resolve();
        await new Promise<void>(resolve => { server.close(() => resolve()); server.closeAllConnections(); });
      }
    });
  }
});

test("official SSE eligibility rejects a missing, quoted, or duplicate sentinel", () => {
  for (const terminal of ["", 'data: "[DONE]"\n\n', "data: [DONE]\n\ndata: [DONE]\n\n"]) {
    const wire = Buffer.from(`data: {}\n\n${terminal}`);
    assert.throws(() => officialStreamValues(wire, openAIChat.terminal), /literal terminal Chat SSE sentinel/);
  }
});

test("an unsafe captured tool response stops before continuation or fixture publication", async t => {
  const dir = mkdtempSync(join(tmpdir(), "chat-comment-guard-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const source = join(import.meta.dirname, "..", "openai-compatible", "recorded", "tool-call-delta");
  const configText = readFileSync(join(source, "config.yaml"), "utf8");
  const cfg = Buffer.from(`stopWhenStepCount: 2\n${configText.replace(/^stopWhenStepCount: .*\n/m, "")}`);
  writeFileSync(join(dir, "config.yaml"), cfg);
  const apiKey = "dummy-provider-key";
  const { config } = readOfficialConfig(join(dir, "config.yaml"), apiKey);
  const request = chatRequestForRecording(config);
  const input = join(source, "input.chunks.txt");
  const wire = Buffer.concat([Buffer.from(": test@example.invalid\n\n"), fixtureResponse(readFileSync(input), openAIChat.provider, input), Buffer.from("data: [DONE]\n\n")]);
  const external = t.mock.method(https, "request", (_options: unknown, respond: (response: IncomingMessage) => void) => {
    const req = new PassThrough();
    req.once("finish", () => {
      const inbound = Object.assign(new PassThrough(), { statusCode: 200, complete: true, headers: { "content-type": "text/event-stream" } });
      respond(inbound as unknown as IncomingMessage);
      inbound.end(wire);
    });
    return req;
  });
  syncBuiltinESMExports();
  t.after(() => { external.mock.restore(); syncBuiltinESMExports(); });
  await assert.rejects(acquireOfficialCase({
    tc: { dir, name: "local-sensitive-capture", provider: openAIChat.provider }, configBytes: cfg,
    protocol: openAIChat, model: config.model, apiKey, client: { name: "openai-node", version: "test" },
    operation: "stream", count: 2, execute: invoke => runChatExchanges(config, request, body => invoke(body, captureChat)),
  }), /local sensitive-content guard/);
  assert.equal(external.mock.callCount(), 1);
  assert.deepEqual(readdirSync(dir), ["config.yaml"]);
});

test("official capture rejects sensitive config and materialized requests before egress", async t => {
  const key = "dummy-operator-key";
  const guard = /local sensitive-content guard/;
  const dir = mkdtempSync(join(tmpdir(), "official-config-guard-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const configPath = join(dir, "config.yaml");
  for (const prompt of [key, '"test\\u0040example.invalid"']) {
    writeFileSync(configPath, `model: gpt-4.1-mini\nprompt: ${prompt}\n`);
    assert.throws(() => readOfficialConfig(configPath, key), guard);
  }
  let captured = 0;
  await assert.rejects(startRecordingProxy({
    provider: "openai-compatible", target: "https://api.openai.com",
    official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: key, requests: [{ messages: [{ role: "user", content: key }] }] },
    onRequest: () => { captured++; }, onResponse: () => { captured++; },
  }), error => {
    assert.match(String(error), guard);
    assert.ok(!String(error).includes(key));
    return true;
  });
  const external = t.mock.method(https, "request", () => { throw new Error("test HTTPS egress prohibited"); });
  syncBuiltinESMExports();
  t.after(() => { external.mock.restore(); syncBuiltinESMExports(); });
  const escapedKey = "dummy\\operator-key";
  await assert.rejects(startRecordingProxy({
    provider: "openai-compatible", target: "https://api.openai.com",
    official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: escapedKey, requests: [{ messages: [{ role: "user", content: escapedKey }] }] },
    onRequest: () => { captured++; }, onResponse: () => { captured++; },
  }), guard);
  const proxy = await startRecordingProxy({
    provider: "openai-compatible", target: "https://api.openai.com",
    official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: key, requests: [{ messages: [{ role: "user", content: "Public prompt" }] }] },
    onRequest: () => { captured++; }, onResponse: () => { captured++; },
  });
  try {
    const result = await fetch(`http://127.0.0.1:${proxy.port}/v1/chat/completions`, {
      method: "POST", headers: { authorization: "Bearer dummy-loopback-token" },
      body: JSON.stringify({ messages: [{ role: "user", content: `test@example.invalid ${key}` }] }),
    });
    assert.equal(result.status, 400);
    assert.ok(!(await result.text()).includes(key));
    assert.deepEqual(proxy.errors, ["official Chat request failed local admission"]);
  } finally {
    await proxy.close();
  }
  assert.equal(external.mock.callCount(), 0);
  assert.equal(captured, 0);
});

test("official unary SDK transport retains complete imported JSON and rejects transport outside the envelope", async t => {
  const dir = join(import.meta.dirname, "..", "openai-compatible", "upstream", "unary-xai-tool-call");
  const imported = readFileSync(join(dir, "input.response.json"));
  const request = chatRequestForRecording({ model: "gpt-4.1-mini", operation: "generate", prompt: "Public offline probe" });
  for (const [name, body, encoding, accepted] of [
    ["exact JSON", imported, undefined, true],
    ["encoded response", imported, "gzip", false],
    ["over-limit body", Buffer.concat([imported, Buffer.alloc(128 * 1024, 32)]), undefined, false],
  ] as const) {
    await t.test(name, async t => {
      const captured: Buffer[] = [];
      const external = t.mock.method(https, "request", (_options: unknown, respond: (response: IncomingMessage) => void) => {
        const req = new PassThrough();
        req.once("finish", () => {
          const inbound = Object.assign(new PassThrough(), { statusCode: 200, complete: true,
            headers: { "content-type": "application/json", ...(encoding ? { "content-encoding": encoding } : {}) } });
          respond(inbound as unknown as IncomingMessage);
          inbound.end(body);
        });
        return req;
      });
      syncBuiltinESMExports();
      t.after(() => { external.mock.restore(); syncBuiltinESMExports(); });
      const proxy = await startRecordingProxy({ provider: openAIChat.provider, operation: "generate", target: openAIChat.origin,
        official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: "dummy-operator-key", requests: [request] },
        onRequest: () => {}, onResponse: (_, bytes) => { captured.push(bytes); },
      });
      try {
        const result = await captureChat({ baseURL: `http://127.0.0.1:${proxy.port}/v1/`, token: "dummy-loopback-token", request }, AbortSignal.timeout(4_000));
        assert.equal(result.completed, accepted);
        assert.equal(external.mock.callCount(), 1);
        assert.deepEqual(captured, accepted ? [imported] : []);
      } finally {
        await proxy.close();
      }
    });
  }
});

test("official proxy rejects even allowlisted tool history with sensitive content appended after startup", async t => {
  const key = "dummy-operator-key";
  const approval: Record<string, unknown>[] = [];
  const external = t.mock.method(https, "request", () => { throw new Error("test HTTPS egress prohibited"); });
  syncBuiltinESMExports();
  t.after(() => { external.mock.restore(); syncBuiltinESMExports(); });
  let captured = 0;
  const proxy = await startRecordingProxy({ provider: openAIChat.provider, target: openAIChat.origin,
    official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: key, requests: approval },
    onRequest: () => { captured++; }, onResponse: () => { captured++; },
  });
  try {
    const late = { messages: [{ role: "tool", tool_call_id: "local-call", content: '{"receipt":"test\\u0040example.invalid"}' }] };
    approval.push(late);
    const response = await fetch(`http://127.0.0.1:${proxy.port}${openAIChat.path}`, {
      method: "POST", headers: { authorization: "Bearer dummy-loopback-token" }, body: JSON.stringify(late),
    });
    assert.equal(response.status, 400);
    assert.ok(!(await response.text()).includes(key));
  } finally {
    await proxy.close();
  }
  assert.equal(external.mock.callCount(), 0);
  assert.equal(captured, 0);
});

test("official profile is explicit and rejects replacement before publishing evidence", async t => {
  assert.equal(officialProfile({}), false);
  assert.equal(officialProfile({ CONFORMANCE_PROFILE: "openai-chat" }), true);
  assert.throws(() => officialProfile({ CONFORMANCE_PROFILE: "other" }), /unsupported conformance profile/);
  await assert.rejects(startRecordingProxy({ provider: "openai-compatible", target: "https://other.example.invalid",
    official: { protocol: openAIChat, proxyToken: "dummy-loopback-token", apiKey: "dummy-openai-token", requests: [{}] }, onResponse: () => {}, onRequest: () => {},
  }), /requires the approved provider HTTPS endpoint/);
  for (const headers of [{ Authorization: "dummy-override" }, { "x-api-key": "dummy-override" }, { "Content-Length": "0" },
    { "Anthropic-Version": "a", "anthropic-version": "b" }] as Record<string, string>[]) {
    await assert.rejects(startRecordingProxy({ provider: "openai-compatible", operation: "stream", target: openAIChat.origin,
      official: { protocol: { ...openAIChat, requestHeaders: headers }, proxyToken: "dummy", apiKey: "dummy", requests: [{}] },
      onResponse: () => {}, onRequest: () => {},
    }), /conflict with proxy-owned headers or each other/);
  }
  const dir = mkdtempSync(join(tmpdir(), "offline-acquisition-staging-test-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const original = readFileSync(join(import.meta.dirname, "..", "openai-compatible", "recorded", "simple-text", "input.chunks.txt"));
  writeFileSync(join(dir, "input.chunks.txt"), original);
  assert.throws(() => commitRecording(dir, stage => {
    for (const name of ["input.sse", ...acquisitionFiles]) {
      writeFileSync(join(stage, name), name === "input.sse" ? fixtureResponse(original, "openai-compatible", "input.chunks.txt") : "offline staging test\n");
    }
  }, "acquisition"), /fresh case directory/);
  assert.deepEqual(readdirSync(dir), ["input.chunks.txt"]);
  assert.deepEqual(readFileSync(join(dir, "input.chunks.txt")), original);
});

test("compatible recording preflight scopes the general key to OpenAI", () => {
  assert.deepEqual(compatibleRecordingEndpoint({ OPENAI_API_KEY: "dummy-openai" }), {
    target: "https://api.openai.com", apiKey: "dummy-openai",
  });
  assert.deepEqual(compatibleRecordingEndpoint({ OPENAI_COMPATIBLE_BASE_URL: "https://chat.example.invalid/v1", OPENAI_COMPATIBLE_API_KEY: "dummy-compatible" }), {
    target: "https://chat.example.invalid", apiKey: "dummy-compatible",
  });
  assert.throws(() => compatibleRecordingEndpoint({ OPENAI_COMPATIBLE_BASE_URL: "https://chat.example.invalid", OPENAI_API_KEY: "dummy-openai" }), /requires OPENAI_COMPATIBLE_API_KEY/);
  assert.throws(() => compatibleRecordingEndpoint({ OPENAI_COMPATIBLE_BASE_URL: "https://chat.example.invalid/other", OPENAI_COMPATIBLE_API_KEY: "dummy-compatible" }), /HTTPS provider origin/);
});

test("invalid compatible setup makes no provider connection and preserves prior evidence", async t => {
  const dir = mkdtempSync(join(tmpdir(), "offline-record-preflight-test-"));
  t.after(() => rmSync(dir, { force: true, recursive: true }));
  const prior = readFileSync(join(import.meta.dirname, "..", "openai-compatible", "upstream", "unary-refusal", "input.response.json"));
  let connections = 0;
  const server = createServer().on("connection", socket => { connections++; socket.destroy(); }).listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => new Promise<void>(resolve => server.close(() => resolve())));
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  {
    writeFileSync(join(dir, "config.yaml"), `model: test\nprompt: hello\noperation: stream\n`);
    writeFileSync(join(dir, "input.response.json"), prior);
    await assert.rejects(recordTestCase({ dir, provider: "openai-compatible", name: "offline-preflight" }, {
      OPENAI_COMPATIBLE_BASE_URL: `https://127.0.0.1:${address.port}`, OPENAI_API_KEY: "dummy-openai",
    }), /requires OPENAI_COMPATIBLE_API_KEY/);
    assert.deepEqual(readFileSync(join(dir, "input.response.json")), prior);
    writeFileSync(join(dir, "config.yaml"), `model: test\nprompt: hello\noperation: stream\nheaders:\n  AuThOrIzAtIoN: dummy-override\n`);
    await assert.rejects(recordTestCase({ dir, provider: "openai-compatible", name: "offline-header-preflight" }, {
      OPENAI_COMPATIBLE_BASE_URL: `https://127.0.0.1:${address.port}`, OPENAI_COMPATIBLE_API_KEY: "dummy-compatible",
    }), /does not accept Authorization overrides/);
    assert.deepEqual(readFileSync(join(dir, "input.response.json")), prior);
  }
  assert.equal(connections, 0);
});

test("proxied recording refuses redirects without forwarding redirect metadata", async t => {
  const backend = createServer((req, res) => {
    req.resume();
    res.writeHead(307, { location: "https://redirect.example.invalid/v1/chat/completions" }).end();
  }).listen(0, "127.0.0.1");
  await once(backend, "listening");
  t.after(() => new Promise<void>(resolve => backend.close(() => resolve())));
  const address = backend.address();
  assert.ok(address && typeof address !== "string");
  {
    const captures: Buffer[] = [];
    const proxy = await startRecordingProxy({ provider: "openai-compatible", target: `http://127.0.0.1:${address.port}`,
      onResponse: (_index, body) => { captures.push(body); }, onRequest: () => {},
    });
    try {
      const request = readFileSync(join(import.meta.dirname, "..", "openai-compatible", "upstream", "unary-refusal", "expected-requests.jsonl"), "utf8");
      const result = await fetch(`http://127.0.0.1:${proxy.port}/v1/chat/completions`, {
        method: "POST", redirect: "manual", body: JSON.stringify(JSON.parse(request).body),
      });
      assert.equal(result.status, 502);
      assert.equal(result.headers.has("location"), false);
      await result.text();
    } finally {
      await proxy.close();
    }
    assert.deepEqual(captures, []);
    assert.deepEqual(proxy.errors, ["provider redirect refused (HTTP 307)"]);
    assert.equal(proxy.requestCount, 1);
  }
});

const bedrockFrame = Buffer.from(
  "0000007a0000003cf92f5b800d3a6d6573736167652d747970650700056576656e740676656e646f7204000000070b3a6576656e742d7479706507000b6d65737361676553746f707b2273746f70526561736f6e223a22656e645f7475726e222c226e223a393030373139393235343734303939337df42b9115",
  "hex",
);

test("Bedrock fetch capture", async () => {
  const originalFetch = globalThis.fetch;
  let releaseCapture: (() => void) | undefined;
  globalThis.fetch = async () => new Response(
    new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(bedrockFrame.subarray(0, 3));
        releaseCapture = () => {
          controller.enqueue(bedrockFrame.subarray(3, 86));
          controller.enqueue(bedrockFrame.subarray(86));
          controller.close();
        };
      },
    }),
    { status: 200, headers: { "content-type": "application/vnd.amazon.eventstream" } },
  );

  try {
    let captured: string | undefined;
    const tap = makeBedrockFetchTap(
      (_index, body) => {
        captured = body;
      },
      () => {},
    );
    const response = await tap.fetch(
      "https://bedrock-runtime.us-east-2.amazonaws.com/model/test/converse-stream",
      {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: "{}",
      },
    );
    const forwarded = response.arrayBuffer();
    let waitFinished = false;
    const waiting = tap.waitForCaptures().then(() => {
      waitFinished = true;
    });

    await new Promise<void>(resolve => setImmediate(resolve));
    assert.equal(waitFinished, false);
    assert.ok(releaseCapture);
    releaseCapture();
    const [body] = await Promise.all([forwarded, waiting]);
    assert.deepEqual(Buffer.from(body), bedrockFrame);
    assert.equal(captured, '{"messageStop":{"stopReason":"end_turn","n":9007199254740993}}\n');
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("Bedrock capture accepts every Smithy header type and preserves payload numbers", async () => {
  const wire = Buffer.from(
    "000000a60000007b5d921deb0d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d65746164617461016100016201016302f9016403ff9c016504000010e1016605ffdfffffffffffff0167060003ff00fe0168070002c3a90169087fffffffffffffff016a09000102030405060708090a0b0c0d0e0f7b0a2020226e223a20393030373139393235343734303939330a7d66745254",
    "hex",
  );
  const capture = await captureBedrockFixture(new Response(wire).body!);
  assert.equal(capture, '{"metadata":{   "n": 9007199254740993 }}\n');
});

test("Bedrock fixture replay preserves the raw inner object and validates all lines", () => {
  const path = "recorded/example/input-2.chunks.txt";
  const valid = '{"messageStop":{"stopReason":"end_turn", "n":9007199254740993}}\n';
  assert.equal(replayBedrockFixture(Buffer.from(valid), path).toString("hex"),
    "0000009000000051a848991b0d3a6d6573736167652d747970650700056576656e740b3a6576656e742d7479706507000b6d65737361676553746f700d3a636f6e74656e742d747970650700106170706c69636174696f6e2f6a736f6e7b2273746f70526561736f6e223a22656e645f7475726e222c20226e223a393030373139393235343734303939337d7772b3cc",
  );
  for (const [escaped, literal] of [["\\ud801\\udc00", "𐐀"], ["\\ufffd", "�"]]) {
    assert.deepEqual(
      replayBedrockFixture(Buffer.from(`{"${escaped}":{}}`), path),
      replayBedrockFixture(Buffer.from(`{"${literal}":{}}`), path),
    );
  }

  for (const invalid of [
    '{"metadata":{',
    '{"metadata":' + ' '.repeat(512 * 1024),
    '{"\\ud800":{}}',
    '\n{}',
    '{"first":{},"second":{}}',
    '{"first":{},"first":{}}',
    '{"metadata":null}',
    '{"":{}}',
    `{"${"x".repeat(32768)}":{}}`,
    `{"metadata":{"x":"${"x".repeat(1024 * 1024)}"}}`,
  ]) {
    assert.throws(() => replayBedrockFixture(Buffer.from(valid + invalid), path), /input-2\.chunks\.txt:2:/);
  }
});

test("Bedrock recording aborts an open malformed response without replacing files", async t => {
  for (const [name, tail, reason] of [
    ["oversized length", "01000001", /exceeds limit/],
    ["impossible header span", "0000002000000011ce53d09f", /headers length exceeds frame size/],
    ["bad prelude CRC", "000000200000000000000000", /prelude checksum mismatch/],
  ] as const) {
    await t.test(name, { timeout: 3000 }, async t => {
      const dir = mkdtempSync(join(tmpdir(), "bedrock-recording-test-"));
      const files = ["input.chunks.txt", "expected.jsonl", "expected-requests.jsonl"];
      const previous = process.env.AWS_BEARER_TOKEN_BEDROCK;
      process.env.AWS_BEARER_TOKEN_BEDROCK = "test-only";
      let stream: ReadableStreamDefaultController<Uint8Array> | undefined;
      let signal: AbortSignal | null | undefined;
      t.mock.method(globalThis, "fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
        signal = init?.signal ?? (input instanceof Request ? input.signal : undefined);
        return new Response(new ReadableStream<Uint8Array>({
          start(controller) {
            stream = controller;
            controller.enqueue(bedrockFrame);
            controller.enqueue(Buffer.from(tail, "hex"));
            signal?.addEventListener("abort", () => controller.error(signal?.reason), { once: true });
          },
        }), { headers: { "content-type": "application/vnd.amazon.eventstream" } });
      });
      try {
        writeFileSync(join(dir, "config.yaml"), "model: offline-test\nprompt: hi\n");
        for (const file of files) writeFileSync(join(dir, file), `original ${file}`);
        await assert.rejects(recordTestCase({ dir, name: "bedrock/offline-test", provider: "bedrock" }), error => {
          assert.match(String(error), /step 1.*frame 2.*byte 122/i);
          assert.match(String(error), reason);
          assert.ok(String(error).includes(dir));
          return true;
        });
        assert.equal(signal?.aborted, true);
        for (const file of files) assert.equal(readFileSync(join(dir, file), "utf8"), `original ${file}`);
      } finally {
        stream?.error(new Error("test completed"));
        if (previous === undefined) delete process.env.AWS_BEARER_TOKEN_BEDROCK;
        else process.env.AWS_BEARER_TOKEN_BEDROCK = previous;
        rmSync(dir, { recursive: true, force: true });
      }
    });
  }
});

test("Bedrock capture reports a body read failure after a complete frame", async t => {
  const error = new Error("connection lost");
  let pulled = false;
  t.mock.method(globalThis, "fetch", async () => new Response(new ReadableStream<Uint8Array>({
    pull(controller) {
      if (pulled) controller.error(error);
      else controller.enqueue(bedrockFrame);
      pulled = true;
    },
  }, { highWaterMark: 0 })));
  const captured: string[] = [];
  const tap = makeBedrockFetchTap((_index, body) => captured.push(body), () => {});
  const response = await tap.fetch("https://bedrock.invalid/converse-stream");
  await assert.rejects(response.arrayBuffer(), /connection lost/);
  await assert.rejects(tap.waitForCaptures(), /step 1.*frame 2.*byte 122.*connection lost/);
  assert.deepEqual(captured, []);
});

test("Bedrock fetch capture rejects malformed frames without publishing partial input", async t => {
  const badPrelude = Buffer.from(bedrockFrame);
  badPrelude[8] ^= 1;
  const badMessage = Buffer.from(bedrockFrame);
  badMessage[badMessage.length - 1] ^= 1;
  const invalidJSON = Buffer.from(
    "000000450000002db0ee54250d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d657461646174616e6f74204a534f4e3a8dc0cd",
    "hex",
  );
  const exception = Buffer.from(
    "0000005d00000034841520a60d3a6d6573736167652d74797065070009657863657074696f6e0b3a6576656e742d7479706507000b6d65737361676553746f707b2273746f70526561736f6e223a22656e645f7475726e227dea920710",
    "hex",
  );
  const cases = [
    ["partial length", bedrockFrame.subarray(0, 3), /incomplete/i],
    ["partial frame", bedrockFrame.subarray(0, -1), /incomplete/i],
    ["prelude CRC", badPrelude, /prelude checksum/i],
    ["message CRC", badMessage, /message checksum/i],
    ["over-limit length without body", Buffer.from("01000001", "hex"), /exceeds/i],
    ["invalid literal newline in JSON payload", Buffer.from(
      "0000006c0000002d7c3f19500d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d657461646174617b2274657874223a22776f756c642062652072657061697265640a776974686f75742076616c69646174696f6e227d76adea1c", "hex",
    ), /invalid JSON/i],
    ["invalid JSON payload", invalidJSON, /JSON/i],
    ["header value crosses into payload", Buffer.from(
      "00000045000000323de659d00d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d6574616461746101780600037b207dbbb49ee8", "hex",
    ), /header/i],
    ["duplicate routing header", Buffer.from(
      "000000510000003fd637142f0d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d657461646174610b3a6576656e742d747970650700036f6e657b7d577c83d2", "hex",
    ), /duplicate.*header/i],
    ["unrepresentable header name", Buffer.from(
      "0000004a000000385f63271f0d3a6d6573736167652d747970650700056576656e740b3a6576656e742d747970650700086d65746164617461095f5f70726f746f5f5f017b7d6a292af1", "hex",
    ), /unrepresentable header/i],
    ["unrepresentable exception", exception, /message-type/i],
  ] as const;
  for (const [name, frame, reason] of cases) {
    await t.test(name, async () => {
      const wire = Buffer.concat([bedrockFrame, frame]);
      const originalFetch = globalThis.fetch;
      globalThis.fetch = async () => new Response(new Uint8Array(wire));
      try {
        const captures: string[] = [];
        const tap = makeBedrockFetchTap((_index, body) => captures.push(body), () => {});
        const response = await tap.fetch("https://bedrock.invalid/converse-stream");
        assert.deepEqual(Buffer.from(await response.arrayBuffer()), wire);
        await assert.rejects(tap.waitForCaptures(), err => {
          assert.match(String(err), /step 1.*frame 2.*byte 122/i);
          assert.match(String(err), reason);
          return true;
        });
        assert.deepEqual(captures, []);
      } finally {
        globalThis.fetch = originalFetch;
      }
    });
  }
});
