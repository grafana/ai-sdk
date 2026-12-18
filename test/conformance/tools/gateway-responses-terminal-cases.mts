import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer, type ServerOptions } from "node:https";
import type { ServerResponse } from "node:http";
import { dirname, join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { parse, stringify } from "yaml";
import { loadConfig, parseRequestSnapshots } from "./common.mts";
import { command } from "./gateway-command.mts";
import { verifyChatReferenceVersion } from "./gateway-chat-client.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { checkResponsesReplayRequest } from "./gateway-responses-inbound.mts";
import {
  assertDirectQuota, assertInterrupted, assertMountedFailed, assertMountedIncomplete, assertMountedQuota,
  responsesDrivers, terminalEvents, terminalTypes, type IncompleteExpectation, type ResponsesDriver, type TerminalCapture,
} from "./gateway-responses-termination.mts";
import type { TerminationMode } from "./gateway-responses-termination-node.mts";
import { loadReplayFixture, type ReplayFixture } from "./replay.mts";

const alias = "responses-conformance";
const publicModel = "public/conformance";
const nativeModel = "gpt-4o-mini";
const partialText = "visible partial output";
const privateDiagnostic = "synthetic backend-only diagnostic";
const typeSSE = "text/event-stream";
const importedCase = "openai-error.1";
const inputFile = "input.chunks.txt";
const quotaTapeHash = "9046a4b9521a02eec098359b70bf8cc89ef1e5338375f91618c73cb650132b25";

const cases = {
  "imported-quota": "upstream",
  "late-failure": "synthetic",
  "native-failure-omitted": "synthetic",
  "incomplete-length": "synthetic",
  "incomplete-content-filter": "synthetic",
  "transport-truncated": "synthetic",
  "caller-canceled": "synthetic",
  "route-deadline": "synthetic",
} as const;
type Case = keyof typeof cases;
type Body = Record<string, unknown>;
type Side = "direct" | "mounted";
type NativeReply = (response: ServerResponse) => void;
export const nativeFaults = ["retry", "method", "path", "host", "credential-role", "media-type", "body-or-reply"] as const;
type NativeFault = typeof nativeFaults[number];

export const terminalRows = Object.entries(cases).flatMap(([scenario, source]) => responsesDrivers.map(driver => ({
  id: `responses-terminal/${scenario}/${driver}`, scenario: scenario as Case, source, driver,
  sides: scenario === "imported-quota" || scenario === "transport-truncated" ? ["direct", "mounted"] as const : ["mounted"] as const,
})));

export type TerminalRow = typeof terminalRows[number];
type TLS = Pick<ServerOptions, "cert" | "key"> & { certificate: string; keyFile: string };
export interface TerminalOptions {
  binaries: string;
  gateway: string;
  tools: string;
  driverFile: string;
  signal: AbortSignal;
  tls: TLS;
  pins: Record<ResponsesDriver, string>;
  protect: (secret: string) => void;
}
interface Exchange {
  side: Side;
  nativeRequests: number;
  nativeFault?: NativeFault;
  invoked: boolean;
  stage: "invocation" | "sdk-wire" | "native" | "complete";
  status?: number;
  sdk?: TerminalCapture["sdk"]["kind"];
  wireEnd?: TerminalCapture["wireEnd"];
  wireTerminals?: string[];
  errorCode?: string;
  incompleteReason?: string;
  backendDisconnected?: boolean;
}
export interface TerminalResult {
  id: string;
  scenario: string;
  source: TerminalRow["source"] | "unclassified";
  driver: ResponsesDriver;
  sdkVersion: string;
  exchanges: Exchange[];
  errors: string[];
  durationMs?: number;
}

export function loadQuota(root: string) {
  const upstream = join(root, "openai", "upstream");
  const index = parse(readFileSync(join(upstream, "INDEX.yaml"), "utf8"));
  assert.equal(index[importedCase], "error", "upstream index no longer maps the quota fixture");
  const dir = join(upstream, "error");
  const config = loadConfig(dir);
  assert.equal(config.model, nativeModel);
  assert.equal(config.expectStreamError, true);
  const sha256 = createHash("sha256").update(readFileSync(join(dir, inputFile))).digest("hex");
  assert.equal(sha256, quotaTapeHash, "upstream quota fixture changed; review against the pinned import");
  const baseline = parse(readFileSync(join(root, "upstream.yaml"), "utf8"));
  const [snapshot, ...extra] = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
  assert.equal(extra.length, 0);
  assert.equal(snapshot.method, "POST");
  assert.equal(snapshot.path, "/v1/responses");
  assert.ok(snapshot.body && typeof snapshot.body === "object" && !Array.isArray(snapshot.body));
  const body = snapshot.body as Body;
  assert.equal(body.model, config.model);
  assert.equal(body.stream, true);
  const fixture = loadReplayFixture({ dir, name: "error", provider: "openai" });
  assert.ok(!fixture.unary && fixture.responses.length === 1);
  return {
    provenance: { fixture: importedCase, input: inputFile, sha256, commit: baseline.upstream.commit as string, version: baseline.packages["@ai-sdk/openai"] as string },
    request: { ...body, store: false },
    response: fixture.responses[0],
  };
}

const usage: IncompleteExpectation["usage"] = { input: 6, cached: 2, output: 4, reasoning: 1 };
const nativeUsage = {
  input_tokens: usage.input, output_tokens: usage.output, total_tokens: usage.input + usage.output,
  input_tokens_details: { cached_tokens: usage.cached }, output_tokens_details: { reasoning_tokens: usage.reasoning },
};
const openItem = { type: "message", id: "msg_synthetic", status: "in_progress", role: "assistant", content: [] };
const emptyText = { type: "output_text", text: "", annotations: [], logprobs: [] };
const filledText = { ...emptyText, text: partialText };
const doneItem = { ...openItem, status: "completed", content: [filledText] };
const nativeResponse = { id: "resp_synthetic", object: "response", created_at: 1750000000,
  model: nativeModel, status: "in_progress", output: [], error: null, incomplete_details: null, usage: null };

function syntheticWire() {
  let sequence = 0;
  const frame = (type: string, body: Body) => `event: ${type}\ndata: ${JSON.stringify({ type, sequence_number: sequence++, ...body })}\n\n`;
  const pos = { item_id: openItem.id, output_index: 0 };
  const part = { ...pos, content_index: 0 };
  const prefix = frame("response.created", { response: nativeResponse }) + frame("response.in_progress", { response: nativeResponse }) +
    frame("response.output_item.added", { output_index: 0, item: openItem }) +
    frame("response.content_part.added", { ...part, part: emptyText }) +
    frame("response.output_text.delta", { ...part, delta: partialText });
  const done = () => frame("response.output_text.done", { ...part, text: partialText, logprobs: [] }) +
    frame("response.content_part.done", { ...part, part: filledText }) +
    frame("response.output_item.done", { output_index: 0, item: doneItem });
  return { prefix, frame, done };
}

export function replyNative(res: ServerResponse, scenario: Case, tape: Buffer) {
  if (scenario === "imported-quota") {
    res.writeHead(200, { "content-type": typeSSE }).end(tape);
    return;
  }
  const { prefix, frame, done } = syntheticWire();
  if (scenario === "transport-truncated") {
    const truncated = prefix + 'event: response.failed\ndata: {"type":"response.failed"';
    res.writeHead(200, { "content-type": typeSSE, "content-length": Buffer.byteLength(truncated) + 1, connection: "close" }).end(truncated);
    return;
  }
  res.writeHead(200, { "content-type": typeSSE });
  if (scenario === "caller-canceled" || scenario === "route-deadline") {
    res.write(prefix);
  } else if (scenario === "late-failure" || scenario === "native-failure-omitted") {
    const closed = prefix + done();
    res.end(scenario === "native-failure-omitted" ? closed : closed + frame("response.failed", {
      response: { ...nativeResponse, status: "failed", output: [doneItem], error: { code: "overloaded_error", message: privateDiagnostic } },
    }));
  } else {
    const reason = scenario === "incomplete-length" ? "max_output_tokens" : "content_filter";
    res.end(prefix + done() + frame("response.incomplete", {
      response: { ...nativeResponse, status: "incomplete", output: [doneItem], incomplete_details: { reason }, usage: nativeUsage },
    }));
  }
}

export async function startTerminalBackend(tls: TLS, caller: string) {
  type Attempt = {
    reply: NativeReply; nativeBody: Body; key: string; requests: number; started: number; label: string; fault?: NativeFault;
    listenerClosed: Promise<{ elapsed: number; ended: boolean }>; closed: (value: { elapsed: number; ended: boolean }) => void;
  };
  let active: Attempt | undefined;
  const errors: string[] = [];
  const server = createServer(tls, async (req, res) => {
    const attempt = active;
    if (!attempt || ++attempt.requests !== 1) {
      if (attempt) attempt.fault = "retry";
      errors.push(attempt ? `${attempt.label}: unexpected native retry` : "unexpected native attempt outside a terminal exchange");
      req.resume();
      res.writeHead(409).end();
      return;
    }
    attempt.started = performance.now();
    res.once("close", () => attempt.closed({ elapsed: performance.now() - attempt.started, ended: res.writableEnded }));
    try {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      checkResponsesReplayRequest(req, Buffer.concat(chunks), attempt.nativeBody, { host: address, credential: attempt.key, caller });
      attempt.reply(res);
    } catch (error) {
      const message = error instanceof Error ? error.message : "";
      attempt.fault = req.method !== "POST" ? "method" : req.url !== "/v1/responses" ? "path" : req.headers.host !== address ? "host"
        : message.startsWith("wrong replay credential role") || message.startsWith("caller token reached") ? "credential-role"
        : req.headers["content-type"]?.split(";", 1)[0] !== "application/json" ? "media-type" : "body-or-reply";
      errors.push(`${attempt.label}: native ${attempt.fault} check failed`);
      res.writeHead(400).end();
    }
  });
  await new Promise<void>((ok, fail) => { server.once("error", fail); server.listen(0, "127.0.0.1", ok); });
  const bound = server.address();
  assert.ok(bound && typeof bound !== "string", "missing terminal native listener address");
  const address = `127.0.0.1:${bound.port}`;
  return {
    url: `https://${address}/v1/`, errors,
    start(nativeBody: Body, key: string, reply: NativeReply, label = "direct control") {
      assert.equal(active, undefined, "overlapping native terminal attempts");
      const { promise, resolve } = Promise.withResolvers<{ elapsed: number; ended: boolean }>();
      active = { reply, nativeBody, key, requests: 0, started: 0, listenerClosed: promise, closed: resolve, label };
      return active;
    },
    stop() { active = undefined; },
    close() {
      return new Promise<void>((ok, fail) => {
        server.close(error => error ? fail(error) : ok());
        server.closeAllConnections();
      });
    },
  };
}

function summarize(capture: TerminalCapture, exchange: Exchange) {
  exchange.status = capture.status;
  exchange.sdk = capture.sdk.kind;
  exchange.wireEnd = capture.wireEnd;
  const events = capture.media?.split(";", 1)[0] === typeSSE ? terminalEvents(capture.wire, true) : [];
  exchange.wireTerminals = events.flatMap(event => terminalTypes.some(type => type === event.type) ? [event.type] : []);
  const last = events.at(-1);
  if (capture.sdk.kind === "http-error" || capture.sdk.kind === "stream-error") exchange.errorCode = capture.sdk.code;
  else if (last?.type === "response.failed") exchange.errorCode = last.response.error?.code;
  if (last?.type === "response.incomplete") exchange.incompleteReason = last.response.incomplete_details?.reason;
}

async function runTerminalGroup(options: TerminalOptions, backendModel: string, rows: () => Iterable<TerminalWorkload>) {
  const { binaries, gateway, tools, driverFile, signal, tls, pins, protect } = options;
  const token = `glsa_${randomUUID()}`;
  const key = `backend-${randomUUID()}`;
  const directKey = `direct-${randomUUID()}`;
  for (const secret of [token, key, directKey]) protect(secret);
  const backend = await startTerminalBackend(tls, token);
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  const report = { publicPath: "", rows: [] as TerminalResult[], errors: [] as string[] };
  try {
    const catalog = stringify({
      providers: { replay: { type: "openai", apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: backend.url } },
      models: { [publicModel]: { name: "Conformance", primary: { provider: "replay", model: backendModel }, aliases: [alias] } },
    });
    host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal, tls });
    report.publicPath = new URL("responses", host.url).pathname;
    assert.match(report.publicPath, /^\/apis\/aigateway\.ext\.grafana\.app\/v1alpha1\/namespaces\/[a-z0-9-]+\/v1\/responses$/);
    for (const { id, scenario, source, driver, sides, body, reply, verify, interruption } of rows()) {
      const startedRow = performance.now();
      const row: TerminalResult = { id, scenario, driver, source, sdkVersion: pins[driver], exchanges: [], errors: [] };
      report.rows.push(row);
      for (const side of sides) {
        signal.throwIfAborted();
        const exchange: Exchange = { side, nativeRequests: 0, invoked: false, stage: "invocation" };
        row.exchanges.push(exchange);
        const isDirect = side === "direct";
        const native = backend.start(body, isDirect ? directKey : key, reply, `${id}/${side}`);
        try {
          const started = Math.floor(Date.now() / 1000);
          const mode: TerminationMode = interruption === "cancel" ? "cancel" : "observe";
          const input = {
            baseURL: isDirect ? backend.url : host.url, token: isDirect ? directKey : token,
            request: isDirect ? body : { ...body, model: alias }, certificate: tls.certificate, termination: mode,
          };
          const invocation = { cwd: tools, input, signal, timeout: 20_000, onSpawn: () => { exchange.invoked = true; } };
          const stdout = await (driver === "openai-go" ? command(driverFile, ["responses"], invocation)
            : command(process.execPath, ["--import", "tsx", join(tools, "gateway-responses-node.mts")], invocation));
          exchange.stage = "sdk-wire";
          const capture = JSON.parse(stdout) as TerminalCapture;
          summarize(capture, exchange);
          verify(capture, { model: publicModel, started, finished: Math.floor(Date.now() / 1000) }, side);
          exchange.stage = "native";
          if (interruption) {
            const timeout = new AbortController();
            try {
              const closed = await Promise.race([native.listenerClosed, delay(2_000, undefined, { signal: timeout.signal })]);
              assert.ok(closed && !closed.ended, "native response did not disconnect before cleanup");
              if (interruption === "deadline") {
                assert.ok(closed.elapsed >= 8_000 && closed.elapsed < 14_000, "disconnect did not occur at the test-host deadline before the SDK timeout");
              } else assert.ok(closed.elapsed < 8_000, "caller did not disconnect before the test-host deadline");
              exchange.backendDisconnected = true;
            } finally { timeout.abort(); }
          }
          assert.equal(native.requests, 1, "terminal scenario did not use exactly one native request");
          exchange.stage = "complete";
        } catch (error) {
          row.errors.push(`${side}/${exchange.stage}: ${String(error)}`);
        } finally {
          exchange.nativeRequests = native.requests;
          exchange.nativeFault = native.fault;
          backend.stop();
        }
      }
      row.durationMs = performance.now() - startedRow;
    }
  } catch (error) {
    report.errors.push(`terminal setup or execution: ${String(error)}`);
  } finally {
    try { await host?.close(); } catch (error) { report.errors.push(`host cleanup: ${String(error)}`); }
    try { await backend.close(); } catch (error) { report.errors.push(`backend cleanup: ${String(error)}`); }
    report.errors.push(...backend.errors);
  }
  return report;
}

interface TerminalWorkload extends Pick<TerminalResult, "id" | "scenario" | "source" | "driver"> {
  body: Body;
  sides: readonly Side[];
  reply: NativeReply;
  interruption?: "cancel" | "deadline";
  verify: (capture: TerminalCapture, identity: { model: string; started: number; finished: number }, side: Side) => void;
}

export async function runResponsesTerminals(options: TerminalOptions, selected: readonly TerminalRow[] = terminalRows) {
  if (selected.some(row => row.driver === "openai-node")) verifyChatReferenceVersion(options.pins["openai-node"]);
  const quota = loadQuota(dirname(options.tools));
  const report = await runTerminalGroup(options, nativeModel, function* () {
    for (const row of selected) {
      const { scenario, driver } = row;
      const interruption = scenario === "caller-canceled" ? "cancel" : scenario === "route-deadline" ? "deadline" : undefined;
      const body: Body = scenario === "imported-quota" ? quota.request : {
        model: nativeModel, input: [{ role: "user", content: [{ type: "input_text", text: "synthetic terminal test" }] }],
        stream: true, store: false, ...(scenario === "incomplete-length" && { max_output_tokens: 16 }),
      };
      yield { ...row, body, interruption, reply: res => replyNative(res, scenario, quota.response), verify(capture, identity, side) {
        switch (scenario) {
          case "imported-quota":
            return side === "direct" ? assertDirectQuota(capture, driver, quota.response.toString("utf8")) : assertMountedQuota(capture, "You exceeded your current quota");
          case "incomplete-length":
          case "incomplete-content-filter":
            return assertMountedIncomplete(capture, driver, identity, { reason: scenario === "incomplete-length" ? "max_output_tokens" : "content_filter", text: partialText, usage });
          case "caller-canceled":
            return assertInterrupted(capture, driver, "cancel", partialText, identity);
          case "route-deadline":
            return assertInterrupted(capture, driver, "deadline", partialText, identity);
          case "transport-truncated":
            if (side === "direct") return assertInterrupted(capture, driver, "transport", partialText);
            return assertMountedFailed(capture, driver, identity, partialText, privateDiagnostic, "premature", false);
          case "native-failure-omitted":
            assertMountedFailed(capture, driver, identity, partialText, privateDiagnostic, "premature", true);
            return assert.throws(() => assertMountedFailed(capture, driver, identity, partialText, privateDiagnostic, "overload", true), /wrong normalized failure category/);
          case "late-failure":
            return assertMountedFailed(capture, driver, identity, partialText, privateDiagnostic, "overload", true);
        }
      } };
    }
  });
  return { ...report, input: quota.provenance };
}

export async function replayMountedIncomplete(options: TerminalOptions, audited: {
  fixture: ReplayFixture;
  request: Body & { model: string };
  expected: IncompleteExpectation & { reason: "max_output_tokens" };
}) {
  const { fixture, request, expected } = audited;
  assert.ok(!fixture.unary && fixture.responses.length === 1 && fixture.responses[0].length > 0, "expected one audited SSE acquisition");
  assert.ok(request.model && request.stream === true && request.store === false && Number.isSafeInteger(request.max_output_tokens),
    "expected the audited length-limited Responses request");
  const scenario = "responses-max-output-tokens";
  const result = await runTerminalGroup(options, request.model, () => responsesDrivers.map(driver => ({
    id: `responses-terminal/${scenario}/${driver}`, scenario, driver, source: "unclassified",
    body: request, sides: ["mounted"], reply: res => { res.writeHead(200, { "content-type": typeSSE }).end(fixture.responses[0]); },
    verify: (capture, identity) => assertMountedIncomplete(capture, driver, identity, expected),
  })));
  assert.equal(result.rows.length, responsesDrivers.length, "missing mounted acquisition replay");
  assert.ok(!result.errors.length && result.rows.every(row => !row.errors.length && row.exchanges.every(exchange => exchange.stage === "complete")),
    "mounted acquired Responses replay failed");
  return result;
}
