import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { checkBackendBearer, discoverChatCases, loadChatCase, loadChatExpectation } from "./gateway-inbound-scenarios.mts";
import { buildInboundGoDriver, captureInboundDriver, checkInboundRequests } from "./gateway-inbound.mts";
import { chatSchemaErrors } from "./gateway-chat-schema.mts";
import { runChatExchanges, type ChatCapture } from "./gateway-chat-client.mts";
import type { Result } from "./gateway-conformance-report.mts";
import { startReplayServer } from "./replay.mts";

const root = resolve(import.meta.dirname, "..");
const gateway = resolve(root, "../../ai-gateway");
const version = JSON.parse(readFileSync(join(import.meta.dirname, "package.json"), "utf8")).dependencies.openai;

test("official Chat driver evidence against direct replay", async t => {
  const directory = mkdtempSync(join(tmpdir(), "recorded-chat-go-"));
  const driver = join(directory, "sdk-driver");
  const token = "direct-backend-key";
  try {
    await buildInboundGoDriver(gateway, driver, t.signal);
    const signal = AbortSignal.any([t.signal, AbortSignal.timeout(90_000)]);
    const cases = discoverChatCases(join(root, "testdata/inbound"));
    for (const tc of cases) {
      const fixture = loadChatCase(tc, version);
      const expected = loadChatExpectation(fixture, version);
      const replay = await startReplayServer(tc.provider, undefined, req => checkBackendBearer(req.headers, token));
      try {
        const session = replay.activate(tc.name, fixture.fixture);
        const result: Pick<Result, "invoked" | "outcome"> = { invoked: false, outcome: "not-executed" };
        const actual = await runChatExchanges(fixture.config, fixture.request, async request => {
          const { sdk, ...projection } = await captureInboundDriver(result, driver, [], {
            input: { baseURL: `${replay.url}/v1/`, token, request }, signal,
          }) as ChatCapture;
          assert.ok(sdk?.result, "direct Go driver did not capture the full SDK result");
          return projection;
        });
        await replay.close();
        assert.equal(result.invoked, true, tc.name);
        assert.deepEqual(replay.stray, [], tc.name);
        checkInboundRequests(expected.nativeRequest, session);
        assert.deepEqual(actual, expected.capture, tc.name);
      } finally {
        await replay.close();
      }
    }

    await t.test("both SDKs deliver an event before release but raw validation rejects data after DONE", async () => {
      const tc = cases.find(tc => tc.name.endsWith("/chat-text"));
      assert.ok(tc);
      const { request, fixture: { responses: [body] } } = loadChatCase(tc, version);
      const assistant = { role: "assistant", content: "Hello.", refusal: null, parsed: null, annotations: [] };
      const verbatim = { ...request, messages: [...request.messages as unknown[], assistant, { role: "user", content: "Continue." }] };
      const opening = body.indexOf("\n\n") + 2;
      assert.ok(opening > 1);
      const done = "data: [DONE]\n\n";
      const trailing = "data: {}\n\n";
      let release: (() => void) | undefined;
      let sent = "";
      const server = createServer((req, res) => {
        req.setEncoding("utf8");
        req.on("data", part => { sent += part; });
        req.once("end", () => {
          res.writeHead(200, { "content-type": "text/event-stream" });
          res.write(body.subarray(0, opening));
          release = () => {
            res.write(body.subarray(opening));
            res.write(done);
            setTimeout(() => res.end(trailing), 25);
          };
        }).resume();
      });
      await new Promise<void>(done => server.listen(0, "127.0.0.1", done));
      const address = server.address();
      assert.ok(address && typeof address === "object");
      try {
        for (const [file, args] of [[driver, []], [process.execPath, ["--import", "tsx", "gateway-chat-node.mts"]]] as const) {
          release = undefined;
          sent = "";
          let released = false;
          const actual = await captureInboundDriver({ invoked: false }, file, [...args], {
            cwd: import.meta.dirname, signal,
            input: { baseURL: `http://127.0.0.1:${address.port}/v1/`, token, request: verbatim, captureWire: true, full: true,
              reportFirstEvent: true, verbatimHistory: true },
            firstEvent() {
              if (!release) return;
              released = true;
              release();
            },
          }) as ChatCapture;
          assert.ok(released, "the SDK must observe an event while replay is still held");
          assert.equal(actual.completed, true);
          assert.deepEqual(JSON.parse(sent), verbatim);
          assert.ok(actual.wire);
          assert.deepEqual(Buffer.from(actual.wire.body, "base64"), Buffer.concat([body, Buffer.from(done + trailing)]));
          assert.throws(() => chatSchemaErrors(actual, true), /terminal Chat SSE sentinel/);
        }
      } finally {
        server.closeAllConnections();
        await new Promise<void>(done => server.close(() => done()));
      }
    });
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
});
