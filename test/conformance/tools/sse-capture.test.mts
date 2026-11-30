import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("records and replays SSE bytes without replacing evidence after failure", async t => {
  const dir = await mkdtemp(join(tmpdir(), "sse-recording-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const textEvent = '{"id":"r","model":"locally-mocked","precise":9007199254740993,"choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}';
  const finishEvent = '{"id":"r","model":"locally-mocked","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}';
  const first = `\uFEFF: heartbeat\r\nevent: original-name\r\ndata:{\r\ndata:${textEvent.slice(1)}\r\n\r\n`;
  const complete = `data:${finishEvent}\n\ndata: [DONE]\n\n`;
  let wire = first + complete;
  let interrupted = false;
  const server = createServer((_, response) => {
    response.writeHead(200, {
      "Content-Type": "text/event-stream",
      ...(interrupted ? { "Content-Length": Buffer.byteLength(wire) + 1 } : {}),
    });
    if (interrupted) response.write(wire, () => response.destroy());
    else response.end(wire);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => new Promise<void>((resolve, reject) => {
    server.close(err => err ? reject(err) : resolve());
  }));
  const listening = server.address();
  assert(listening && typeof listening !== "string");
  t.mock.method(console, "error", () => {});
  const url = process.env.OPENAI_COMPATIBLE_BASE_URL;
  const key = process.env.OPENAI_COMPATIBLE_API_KEY;
  process.env.OPENAI_COMPATIBLE_BASE_URL = `http://127.0.0.1:${listening.port}`;
  process.env.OPENAI_COMPATIBLE_API_KEY = "synthetic-key";
  t.after(() => {
    if (url === undefined) delete process.env.OPENAI_COMPATIBLE_BASE_URL;
    else process.env.OPENAI_COMPATIBLE_BASE_URL = url;
    if (key === undefined) delete process.env.OPENAI_COMPATIBLE_API_KEY;
    else process.env.OPENAI_COMPATIBLE_API_KEY = key;
  });

  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: hi\n");
  const { recordTestCase } = await import("./record.mts");
  const scenario = { name: "synthetic SSE", dir, provider: "openai-compatible" };
  await writeFile(join(dir, "input.chunks.txt"), "{}\n");
  await recordTestCase(scenario);
  const files = ["input.sse", "expected.jsonl", "expected-requests.jsonl"];
  const before = await Promise.all(files.map(file => readFile(join(dir, file))));
  assert.deepEqual(before[0], Buffer.from(wire));
  assert.match(before[1].toString(), /"delta":"hello"/);
  const { generateExpected } = await import("./generate.mts");
  await generateExpected(scenario);
  assert.deepEqual(await readFile(join(dir, "expected.jsonl")), before[1]);
  await assert.rejects(readFile(join(dir, "input.chunks.txt")), { code: "ENOENT" });
  const entries = (await readdir(dir)).sort();

  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: changed\n");
  for (const [suffix, message] of [
    ["data: []\n\n", /provider stream failed/],
    [`data:${finishEvent}\n`, /recording requires a final LF-terminated blank line/],
    [`data:${finishEvent}\r\r`, /recording requires a final LF-terminated blank line/],
    ["", /Failed to process successful response|provider stream failed|Captured 0 response/],
  ] as const) {
    interrupted = suffix === "";
    wire = first.replace("hello", "changed delta") + complete + suffix;
    await assert.rejects(recordTestCase(scenario), message);
    assert.deepEqual((await readdir(dir)).sort(), entries);
    assert.deepEqual(await Promise.all(files.map(file => readFile(join(dir, file)))), before);
  }
});
