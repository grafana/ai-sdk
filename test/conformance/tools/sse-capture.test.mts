import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createEventSourceResponseHandler } from "@ai-sdk/provider-utils";
import { EventSourceParserStream } from "eventsource-parser/stream";
import { z } from "zod";
import { captureSSEFixture } from "./sse-capture.mts";

type Vector = {
  name: string;
  wire: string;
  events: string[];
  fixture?: string[];
  captureError?: string;
  pinnedDropsLast?: boolean;
  pinnedAlternateBOM?: { events: string[]; byteSplits: number[]; atOrAfter?: number };
  pinnedHandler?: unknown[];
  provider?: string;
};

const vectors = JSON.parse(await readFile(
  new URL("../../../internal/sse/testdata/framing.json", import.meta.url), "utf8",
)) as Vector[];
const encoder = new TextEncoder();

for (const tc of vectors) {
  test(`SSE framing: ${tc.name}`, async () => {
    const wire = encoder.encode(tc.wire);
    const capture = () => captureSSEFixture(wire, "case: step 2", tc.provider ?? "openai-compatible");
    if (tc.captureError) {
      assert.throws(capture, new RegExp(`^Error: case: step 2: .*${tc.captureError}`));
    } else {
      assert.equal(capture(), tc.fixture!.map(line => line + "\n").join(""));
    }

    const splits = Array.from({ length: wire.length + 1 }, (_, at) => [
      wire.subarray(0, at),
      wire.subarray(at),
    ]);
    splits.push(Array.from(wire, (_, at) => wire.subarray(at, at + 1)));

    for (const [at, chunks] of splits.entries()) {
      const context = at > wire.length ? "one-byte chunks" : `split at byte ${at}`;
      const source = () => new ReadableStream<Uint8Array<ArrayBuffer>>({
        start(controller) {
          for (const chunk of chunks) controller.enqueue(chunk);
          controller.close();
        },
      });
      const pinned = source().pipeThrough(new TextDecoderStream())
        .pipeThrough(new EventSourceParserStream({ maxBufferSize: 64 * 1024 * 1024 }));
      const data: string[] = [];
      for await (const event of pinned) data.push(event.data);
      const alternate = tc.pinnedAlternateBOM;
      const expected = alternate && at <= wire.length &&
        (alternate.byteSplits.includes(at) || at >= (alternate.atOrAfter ?? Infinity))
        ? alternate.events
        : tc.pinnedDropsLast ? tc.events.slice(0, -1) : tc.events;
      assert.deepEqual(data, expected, context);

      if (tc.pinnedHandler) {
        const { value } = await createEventSourceResponseHandler(z.record(z.string(), z.unknown()))({
          response: new Response(source()),
          url: "https://example.test",
          requestBodyValues: {},
        });
        const events: unknown[] = [];
        for await (const event of value) {
          if (!event.success) throw event.error;
          events.push(event.value);
        }
        assert.deepEqual(events, tc.pinnedHandler, context);
      }
    }
  });
}

test("rejects invalid UTF-8 instead of recording replacement characters", () => {
  assert.throws(
    () => captureSSEFixture(
      Buffer.concat([Buffer.from("data: []\n\n"), Uint8Array.of(0xff)]),
      "step 1", "openai-compatible",
    ),
    /step 1: SSE capture is not valid UTF-8/,
  );
});

test("the Go replay line boundary includes a byte for LF", () => {
  const base = '{"text":"é"}';
  const exact = base + " ".repeat(1024 * 1024 - 1 - Buffer.byteLength(base));
  const capture = (line: string) => captureSSEFixture(Buffer.from(`data:${line}\n\n`), "step 1", "openai-compatible");
  assert.equal(capture(exact), exact + "\n");
  assert.throws(() => capture(exact + " "), /step 1: SSE event 1 exceeds the Go SSE replay line limit/);
});

test("recording validates SSE before replacing an existing fixture set", async t => {
  const dir = await mkdtemp(join(tmpdir(), "sse-recording-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const textEvent = '{"id":"r","model":"locally-mocked","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}';
  const finishEvent = '{"id":"r","model":"locally-mocked","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}';
  const first = `data:{\r\ndata:${textEvent.slice(1)}\r\n\r\n`;
  let wire = first + `data:${finishEvent}\n\n`;
  const server = createServer((_, response) => {
    response.writeHead(200, { "Content-Type": "text/event-stream" });
    response.end(wire);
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
  await recordTestCase(scenario);
  const files = ["input.chunks.txt", "expected.jsonl", "expected-requests.jsonl"];
  const before = await Promise.all(files.map(file => readFile(join(dir, file), "utf8")));
  assert.equal(before[0], `{ ${textEvent.slice(1)}\n${finishEvent}\n`);
  const entries = (await readdir(dir)).sort();

  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: changed\n");
  for (const [suffix, message] of [
    ["data: []\n\n", /step 1: SSE event 3 is not a JSON object/],
    [`data:${finishEvent}\n`, /step 1: incomplete SSE event at EOF/],
    [`data:${finishEvent}\r\r`, /step 1: terminal CR/],
  ] as const) {
    wire = first.replace("hello", "changed delta") + `data:${finishEvent}\n\n` + suffix;
    await assert.rejects(recordTestCase(scenario), message);
    assert.deepEqual((await readdir(dir)).sort(), entries);
    assert.deepEqual(await Promise.all(files.map(file => readFile(join(dir, file), "utf8"))), before);
  }
});
