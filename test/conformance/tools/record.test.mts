import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { captureBedrockFixture, replayBedrockFixture } from "./bedrock-framing.mts";
import {
  commitRecording,
  makeBedrockFetchTap,
  normalizeRecordingValue,
  recordTestCase,
  resolveRecordingPlaceholders,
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

// Frames encoded independently using Python's struct and zlib.crc32 (not Smithy).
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
