import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { once } from "node:events";
import { mkdirSync, writeFileSync } from "node:fs";
import { mkdir, mkdtemp, readdir, readFile, rename, rm, symlink, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

test("generator runs from a symlinked CLI path but not on import", async t => {
  const dir = await mkdtemp(join(tmpdir(), "generate-cli-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const tools = join(dir, "tools");
  await symlink(import.meta.dirname, tools, "dir");
  const scenario = "__missing_generate_cli_guard_fixture__";
  const run = (...args: string[]) => spawnSync(process.execPath, ["--import", "tsx", ...args], {
    cwd: import.meta.dirname,
    encoding: "utf8",
    timeout: 10_000,
  });

  const cli = run(join(tools, "generate.mts"), "--scenario", scenario);
  assert.ifError(cli.error);
  assert.equal(cli.status, 1, cli.stderr);
  assert.match(cli.stderr, /No test cases found/);

  const imported = run("--input-type=module", "--eval", 'await import("./generate-fixtures.mts")',
    "--", "import-probe", "--scenario", scenario);
  assert.ifError(imported.error);
  assert.equal(imported.status, 0, imported.stderr);
  assert.equal(imported.stdout + imported.stderr, "");
});

test("records and replays SSE bytes without replacing evidence after failure", async t => {
  const dir = await mkdtemp(join(tmpdir(), "sse-recording-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const textEvent = '{"id":"r","model":"locally-mocked","precise":9007199254740993,"choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}';
  const finishEvent = '{"id":"r","model":"locally-mocked","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}';
  const first = `\uFEFF: heartbeat\r\nevent: original-name\r\ndata:{\r\ndata:${textEvent.slice(1)}\r\n\r\n`;
  const complete = `data:${finishEvent}\n\ndata: [DONE]\n\n`;
  let wire = first + complete;
  let interrupted = false;
  let mediaType = "text/event-stream";
  const server = createServer((_, response) => {
    response.writeHead(200, {
      "Content-Type": mediaType,
      "Content-Encoding": "Identity",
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
  const target = `http://127.0.0.1:${listening.port}`;
  for (const name of ["OPENAI_COMPATIBLE_API_KEY", "OPENAI_API_KEY"]) {
    const previous = process.env[name];
    process.env[name] = "synthetic-key";
    t.after(() => {
      if (previous === undefined) delete process.env[name];
      else process.env[name] = previous;
    });
  }

  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: hi\n");
  const { commitRecording, recordTestCase } = await import("./record.mts");
  const scenario = { name: "synthetic SSE", dir, provider: "openai-compatible" };
  await writeFile(join(dir, "input-01.chunks.txt"), "{}\n");
  await recordTestCase(scenario, process.env, target);
  const files = ["input.sse", "expected.jsonl", "expected-requests.jsonl"];
  const before = await Promise.all(files.map(file => readFile(join(dir, file))));
  assert.deepEqual(before[0], Buffer.from(wire));
  assert.match(before[1].toString(), /"delta":"hello"/);
  const { generateExpected } = await import("./generate-fixtures.mts");
  const replayWire = Buffer.concat([before[0], Buffer.from(": tail\r")]);
  await writeFile(join(dir, "input.sse"), replayWire);
  const request = globalThis.fetch;
  const replayFetch = t.mock.method(globalThis, "fetch", async (...args: Parameters<typeof fetch>) => {
    assert.match(String(args[0]), /^http:\/\/127\.0\.0\.1:/);
    const response = await request(...args);
    assert.equal(response.headers.get("Content-Type"), "text/event-stream");
    assert.deepEqual(Buffer.from(await response.clone().arrayBuffer()), replayWire);
    return response;
  });
  await generateExpected(scenario);
  assert.equal(replayFetch.mock.callCount(), 1);
  replayFetch.mock.restore();
  await writeFile(join(dir, "input.sse"), before[0]);
  assert.deepEqual(await readFile(join(dir, "expected.jsonl")), before[1]);
  await assert.rejects(readFile(join(dir, "input-01.chunks.txt")), { code: "ENOENT" });
  for (const names of [["input-1.sse", "input-2.chunks.txt"], ["input-01.sse"]]) {
    assert.throws(() => commitRecording(dir, stage => {
      for (const name of names) writeFileSync(join(stage, name), before[0]);
      writeFileSync(join(stage, "expected.jsonl"), "");
      writeFileSync(join(stage, "expected-requests.jsonl"), "");
    }), /complete fixture set/);
  }
  assert.throws(() => commitRecording(dir, stage => {
    mkdirSync(join(stage, "input.sse"));
    writeFileSync(join(stage, "expected.jsonl"), "");
    writeFileSync(join(stage, "expected-requests.jsonl"), "");
  }), /complete fixture set/);
  const entries = (await readdir(dir)).sort();
  const nested = join(dir, "input-01.sse");
  await mkdir(nested);
  await writeFile(join(nested, "keep"), "not a fixture");
  await assert.rejects(recordTestCase(scenario, process.env, target), /not a regular file/);
  assert.equal(await readFile(join(nested, "keep"), "utf8"), "not a fixture");
  await rm(nested, { recursive: true });

  const extra = join(dir, "input\n.chunks.txt");
  await writeFile(extra, "{}\n");
  await assert.rejects(generateExpected(scenario), /cannot be combined with other replay inputs/);
  await assert.rejects(recordTestCase(scenario, process.env, target), /incompatible existing replay inputs/);
  await rm(extra);
  assert.deepEqual(await Promise.all(files.map(file => readFile(join(dir, file)))), before);

  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: changed\n");
  for (const [suffix, message] of [
    ["data: []\n\n", /provider stream failed/],
    [`data:${finishEvent}\n`, /recording requires a final LF-terminated blank line/],
    [`data:${finishEvent}\r\r`, /recording requires a final LF-terminated blank line/],
    ["", /Failed to process successful response|provider stream failed|Captured 0 response/],
  ] as const) {
    interrupted = suffix === "";
    wire = first.replace("hello", "changed delta") + complete + suffix;
    await assert.rejects(recordTestCase(scenario, process.env, target), message);
    assert.deepEqual((await readdir(dir)).sort(), entries);
    assert.deepEqual(await Promise.all(files.map(file => readFile(join(dir, file)))), before);
  }

  interrupted = false;
  mediaType = "text/plain";
  wire = first + complete;
  await assert.rejects(recordTestCase(scenario, process.env, target), /Captured 0 response/);

  mediaType = "text/event-stream";
  wire = 'data: {"type":"response.failed","sequence_number":1,"response":{"error":null}}\n\n';
  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: changed\nstreamOptions:\n  sendFinish: false\n");
  await assert.rejects(recordTestCase({ ...scenario, provider: "openai" }, process.env, target), /provider stream failed/);
  assert.deepEqual((await readdir(dir)).sort(), entries);
  assert.deepEqual(await Promise.all(files.map(file => readFile(join(dir, file)))), before);

  await rename(join(dir, "input.sse"), join(dir, "input-1.sse"));
  await writeFile(join(dir, "input-3.sse"), before[0]);
  await assert.rejects(generateExpected(scenario), /numbered replay inputs must be contiguous: missing input-2\.sse/);
  await rename(join(dir, "input-3.sse"), join(dir, "input-2.sse"));
  await writeFile(join(dir, "expected.jsonl"), "prior UI evidence\n");
  await writeFile(join(dir, "expected-requests.jsonl"), "prior request evidence\n");
  await assert.rejects(generateExpected(scenario), /replay consumed 1 of 2 inputs/);
  assert.equal(await readFile(join(dir, "expected.jsonl"), "utf8"), "prior UI evidence\n");
  assert.equal(await readFile(join(dir, "expected-requests.jsonl"), "utf8"), "prior request evidence\n");
  await writeFile(join(dir, "config.yaml"), "model: locally-mocked\nprompt: changed\noperation: generate\n");
  await writeFile(join(dir, "input.response.json"), "{}\n");
  await assert.rejects(generateExpected(scenario), /input\.response\.json cannot be combined with other replay inputs/);
});

test("rejects unusable Responses captures before replacing evidence", async t => {
  const item = { type: "message", id: "msg_test" };
  const completed = (delta: string) => [
    { type: "response.output_item.added", output_index: 0, item },
    { type: "response.output_text.delta", output_index: 0, item_id: item.id, delta },
    { type: "response.output_item.done", output_index: 0, item },
    { type: "response.completed", response: {} },
  ].map(event => `data:${JSON.stringify(event)}\n\n`).join("");
  let wire: string;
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
  const target = `http://127.0.0.1:${listening.port}`;
  const key = process.env.OPENAI_API_KEY;
  process.env.OPENAI_API_KEY = "synthetic-key";
  t.after(() => {
    if (key === undefined) delete process.env.OPENAI_API_KEY;
    else process.env.OPENAI_API_KEY = key;
  });

  const { recordTestCase } = await import("./record.mts");
  const { generateExpected } = await import("./generate-fixtures.mts");
  for (const [name, capture, structured, message] of [
    ["interrupted finish", "\n\n", false, /provider stream failed/],
    ["malformed output", completed("broken"), true, /assertOutputValue requires non-null parsed output: .*could not parse/],
    ["null output", completed("null"), true, /assertOutputValue requires non-null parsed output/],
  ] as const) {
    await t.test(name, async t => {
      const dir = await mkdtemp(join(tmpdir(), "responses-recording-"));
      t.after(() => rm(dir, { recursive: true, force: true }));
      const config = "model: locally-mocked\nprompt: hi\nstreamOptions:\n  sendFinish: false\n";
      await writeFile(join(dir, "config.yaml"), config + (structured
        ? "assertOutputValue: true\nresponseFormat:\n  type: json\n  outputMode: json\n"
        : ""));
      const scenario = { name, dir, provider: "openai" };
      wire = completed("false");
      await recordTestCase(scenario, process.env, target);
      assert.deepEqual(await readFile(join(dir, "input.sse")), Buffer.from(wire));
      await generateExpected(scenario);
      if (structured) {
        assert.equal(JSON.parse(await readFile(join(dir, "expected-object.json"), "utf8")), false);
      }
      const entries = (await readdir(dir)).sort();
      const snapshot = () => Promise.all(entries.map(file => readFile(join(dir, file))));
      const before = await snapshot();
      wire = capture;
      await assert.rejects(recordTestCase(scenario, process.env, target), message);
      assert.deepEqual((await readdir(dir)).sort(), entries);
      assert.deepEqual(await snapshot(), before);
    });
  }
});
