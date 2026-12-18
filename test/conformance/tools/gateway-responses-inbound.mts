import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import type { IncomingMessage } from "node:http";
import { join } from "node:path";
import { TLSSocket } from "node:tls";
import Ajv, { type AnySchema } from "ajv";
import type { Agent } from "undici";
import { stringify } from "yaml";
import type { Response, ResponseOutputItem, ResponseStreamEvent } from "openai/resources/responses/responses";
import { loadConfig, parseRequestSnapshots, type Config, type TestCase } from "./common.mts";
import type { DriverInput } from "./gateway-chat-client.mts";
import { rowResult, type Identity } from "./gateway-conformance-report.mts";
import { addRowErrors, invokeClient, type Execution } from "./gateway-matrix.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { type prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { loadReplayFixture, replayInputFiles, replayRequestErrors, startReplayServer, type ReplayServer, type ReplaySession } from "./replay.mts";

export const responsesAPI = "openai-responses";
export const responsesGoModule = "github.com/openai/openai-go/v4";
export const responsesCases = ["simple-text", "tool-call", "structured-json-output"] as const;
const routeAlias = "responses-conformance";
const publicModel = "public/conformance";
const nativePath = "/v1/responses";
const drivers = ["openai-go", "openai-node"] as const;
type Driver = typeof drivers[number];
type Stage = "setup" | "client-invocation" | "native-request" | "sdk-outcome" | "cleanup";
type Body = Record<string, unknown>;

function object(value: unknown): Body {
  assert.ok(value && typeof value === "object" && !Array.isArray(value));
  return value as Body;
}

export function recordedStructuredValidator(request: Body, declaration: Config["responseFormat"]) {
  if (!declaration) {
    assert.equal(request.text, undefined, "undeclared structured Responses request");
    return;
  }
  assert.ok(request.text, "recorded structured output requires a native text format");
  const format = object(object(request.text).format);
  const schema = object(format.schema);
  assert.equal(format.type, "json_schema");
  assert.equal(format.strict, true);
  assert.equal(format.name, declaration.name);
  assert.deepEqual(schema, declaration.schema);
  assert.notEqual(schema.$async, true, "recorded Responses schema must be synchronous");
  const validate = new Ajv().compile(schema as AnySchema);
  return (text: string) => assert.equal(validate(JSON.parse(text)), true, "SDK output does not match the recorded request schema");
}

interface Capture {
  events: ResponseStreamEvent[];
  wire?: ResponseStreamEvent[];
  interim: { sequence: number; value: string }[];
  final: Response;
  text: string;
  call?: { call_id: string; name: string; arguments: string };
}

export function responsesRows(root: string, pins: Record<Driver, string>) {
  return responsesCases.flatMap(name => drivers.map(driver => {
    assert.ok(pins[driver], `missing pin for ${driver}`);
    const tc: TestCase = { provider: "openai", name, dir: join(root, "openai", "recorded", name) };
    return {
      id: `inbound/${name}/${responsesAPI}/${driver}`, scenario: name, tc, driver, client: driver,
      clientVersion: pins[driver], referenceVersion: pins[driver], inboundAPI: responsesAPI, nativeBackend: responsesAPI,
      source: "recorded" as const, lane: "inbound" as const, host: "platform-test-host" as const,
    };
  }));
}

type Row = Identity & { driver: Driver; tc: TestCase };

function usage(response: Response) {
  const u = response.usage;
  assert.ok(u, "terminal usage missing");
  const values = [u.input_tokens, u.output_tokens, u.total_tokens, u.input_tokens_details.cached_tokens,
    u.input_tokens_details.cache_write_tokens, u.output_tokens_details.reasoning_tokens];
  assert.ok(values.every(n => Number.isSafeInteger(n) && n >= 0), "invalid terminal usage");
  assert.ok(u.input_tokens > 0 && u.output_tokens > 0);
  assert.equal(u.total_tokens, u.input_tokens + u.output_tokens);
  return values;
}

function completedItem(item: ResponseOutputItem) {
  assert.ok(item.type === "message" || item.type === "function_call", `unsupported recorded item: ${item.type}`);
  assert.equal(item.status, "completed");
  switch (item.type) {
    case "message": {
      assert.equal(item.role, "assistant");
      assert.equal(item.content.length, 1);
      const part = item.content[0];
      assert.equal(part.type, "output_text");
      return { type: item.type, value: part.text };
    }
    case "function_call":
      assert.ok(item.call_id && item.name);
      return { type: item.type, value: item.arguments, callID: item.call_id, name: item.name };
  }
}

export function recordedResponsesOutcome(response: Response) {
  assert.equal(response.status, "completed");
  assert.equal(response.error, null, "completed response contains an error");
  assert.equal(response.incomplete_details, null, "completed response contains an incomplete reason");
  assert.ok(Array.isArray(response.output) && response.output.length === 1, "completed response is missing the recorded item");
  return { ...completedItem(response.output[0]), usage: usage(response) };
}

export function observeResponses(capture: Capture, driver: Driver) {
  const observed = observeRecordedTurn(capture, capture.events, driver);
  if (driver === "openai-node") {
    assert.ok(capture.wire, "missing raw Node Responses frames");
    assert.deepEqual(observeRecordedTurn(capture, capture.wire, driver), observed, "SDK observation differs from the raw wire");
  }
  return observed;
}

function observeRecordedTurn(capture: Capture, events: ResponseStreamEvent[], driver: Driver) {
  const { interim, final } = capture;
  const [created, inProgress, added, ...remaining] = events;
  assert.equal(created?.type, "response.created");
  assert.equal(inProgress?.type, "response.in_progress");
  assert.equal(added?.type, "response.output_item.added");
  assert.ok(created.response.id.startsWith("resp_"));
  for (const { response } of [created, inProgress]) {
    assert.equal(response.id, created.response.id);
    assert.equal(response.model, created.response.model);
    assert.equal(response.status, "in_progress");
    assert.deepEqual(response.output, []);
  }
  const { item } = added;
  assert.equal(added.output_index, 0);
  assert.ok(item.type === "message" || item.type === "function_call");
  assert.equal(item.status, "in_progress");
  const message = item.type === "message";
  assert.ok(item.id?.startsWith(message ? "msg_" : "fc_"));
  if (item.type === "message") {
    assert.equal(item.role, "assistant");
    assert.deepEqual(item.content, []);
  } else {
    assert.equal(item.type, "function_call");
    assert.equal(item.arguments ?? "", "");
  }
  const terminal = remaining.pop();
  const done = remaining.pop();
  assert.equal(terminal?.type, "response.completed");
  assert.equal(done?.type, "response.output_item.done");
  assert.equal(done.output_index, 0);
  assert.equal(done.item.id, item.id);
  const outcome = completedItem(done.item);
  assert.equal(outcome.type, item.type);
  if (item.type === "function_call") {
    assert.equal(outcome.callID, item.call_id);
    assert.equal(outcome.name, item.name);
  }
  if (message) {
    const partAdded = remaining.shift();
    const partDone = remaining.pop();
    assert.equal(partAdded?.type, "response.content_part.added");
    assert.equal(partDone?.type, "response.content_part.done");
    for (const event of [partAdded, partDone]) {
      assert.deepEqual([event.output_index, event.content_index, event.item_id], [0, 0, item.id]);
      assert.equal(event.part.type, "output_text");
      assert.equal(event.part.text, event === partAdded ? "" : outcome.value);
    }
  }
  const deltaDone = remaining.pop();
  assert.ok(remaining.length > 1, "expected multiple actual interim events");
  assert.equal(interim.length, remaining.length, "SDK did not observe every interim event");
  let value = "";
  remaining.forEach((event, index) => {
    if (message) {
      assert.equal(event.type, "response.output_text.delta");
      assert.equal(event.content_index, 0);
    } else assert.equal(event.type, "response.function_call_arguments.delta");
    assert.deepEqual([event.output_index, event.item_id], [0, item.id]);
    value += event.delta;
    assert.deepEqual(interim[index], { sequence: event.sequence_number, value: driver === "openai-node" ? value : event.delta });
  });
  if (message) {
    assert.equal(deltaDone?.type, "response.output_text.done");
    assert.equal(deltaDone.content_index, 0);
    assert.equal(deltaDone.text, value);
  } else {
    assert.equal(deltaDone?.type, "response.function_call_arguments.done");
    assert.equal(deltaDone.arguments, value);
  }
  assert.deepEqual([deltaDone.output_index, deltaDone.item_id], [0, item.id]);
  assert.equal(outcome.value, value);
  assert.ok(value.length);
  assert.equal(capture.text, message ? value : "");
  assert.deepEqual(capture.call, outcome.type === "function_call" ? { call_id: outcome.callID, name: outcome.name, arguments: value } : undefined);
  assert.ok(final, "SDK did not complete");
  const terminalUsage = usage(terminal.response);
  for (const response of [terminal.response, final]) {
    assert.equal(response.id, created.response.id);
    assert.equal(response.model, created.response.model);
    assert.deepEqual(recordedResponsesOutcome(response), { ...outcome, usage: terminalUsage });
    assert.equal(response.output[0].id, item.id);
  }
  assert.deepEqual(events.map(event => event.sequence_number), events.map((_, i) => i), "event sequence is not contiguous");
  return { ...outcome, events: events.map(event => event.type), interim, usage: terminalUsage };
}

export function checkResponsesReplayRequest(
  request: Pick<IncomingMessage, "method" | "url" | "headers">, body: Buffer, expectedBody: Body,
  { host, credential, caller }: { host: string; credential: string; caller: string },
) {
  assert.equal(request.method, "POST");
  assert.equal(request.url, nativePath);
  assert.equal(request.headers.host, host);
  assert.equal(request.headers.authorization === `Bearer ${credential}`, true, "wrong replay credential role");
  assert.ok(!Object.values(request.headers).some(value => String(value).includes(caller)), "caller token reached native backend");
  assert.equal(request.headers["content-type"]?.split(";", 1)[0], "application/json");
  assert.deepEqual(JSON.parse(body.toString("utf8")), expectedBody, "native Responses request body differs from the recorded snapshot");
}

type Refusal = { method: string; authenticated: boolean; status: number; allow?: string; parameter?: unknown };

async function refusals(url: string, token: string, request: Body, signal: AbortSignal, dispatcher: Agent, outcomes: Refusal[]) {
  for (const probe of [
    { method: "POST", token: undefined, status: 401 },
    { method: "GET", token, status: 405 },
    { method: "POST", token, status: 400 },
  ]) {
    const options = {
      method: probe.method, signal, dispatcher, redirect: "error" as const,
      headers: { ...(probe.token ? { authorization: `Bearer ${probe.token}` } : {}), "content-type": "application/json" },
      ...(probe.method === "POST" ? { body: JSON.stringify(probe.token ? { ...request, store: true } : request) } : {}),
    };
    const response = await fetch(url, options);
    const raw = await response.text();
    const refusal: Refusal = { method: probe.method, authenticated: !!probe.token, status: response.status };
    outcomes.push(refusal);
    assert.equal(response.status, probe.status, `unexpected ${probe.method} refusal status`);
    if (probe.method === "GET") {
      const allow = response.headers.get("allow");
      assert.equal(allow, "POST");
      refusal.allow = allow;
    }
    if (probe.status === 400) {
      const parameter: unknown = JSON.parse(raw).error.param;
      assert.equal(parameter, "store");
      refusal.parameter = parameter;
    }
  }
}

export async function attemptResponses(
  row: Row, execution: Execution<Stage>, artifact: string,
  options: { binaries: string; gateway: string; tools: string; signal: AbortSignal; driverFile: string; protect: (secret: string) => void;
    save: (path: string, value: unknown) => void; tls: Awaited<ReturnType<typeof prepareResponsesReplayTLS>> },
) {
  const { binaries, gateway, tools, signal, driverFile, protect, save, tls } = options;
  const evidence: Record<string, unknown> = {};
  const key = `backend-${randomUUID()}`;
  const token = `glsa_${randomUUID()}`;
  protect(key);
  protect(token);
  let expectation: { body: Body; credential: string } | undefined;
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  let directReplay: ReplayServer | undefined;
  let nativeReplay: ReplayServer | undefined;
  try {
    const config = loadConfig(row.tc.dir);
    const fixture = loadReplayFixture(row.tc);
    const inputs = replayInputFiles(row.tc.dir);
    const snapshots = parseRequestSnapshots(readFileSync(join(row.tc.dir, "expected-requests.jsonl"), "utf8"));
    assert.equal(snapshots.length, inputs.length);
    assert.ok(!fixture.unary && inputs.every(input => input.endsWith(".chunks.txt")));
    evidence.inputs = inputs.map(name => ({ name, sha256: createHash("sha256").update(readFileSync(join(row.tc.dir, name))).digest("hex") }));
    evidence.provenance = "Vercel adapter OpenAI provider recording (native JSONL events, not original SSE or an official SDK acquisition)";
    const nativeBodies = snapshots.map(snapshot => {
      assert.equal(snapshot.method, "POST");
      assert.equal(snapshot.path, nativePath);
      const body = object(snapshot.body);
      assert.equal(body.stream, true);
      assert.ok(body.store === undefined || body.store === false);
      return { ...body, store: false } as Body;
    });
    const first = nativeBodies[0];
    const model = config.model;
    assert.equal(first.model, model);
    const turns = config.stopWhenStepCount ?? 1;
    assert.ok(turns === 1 || turns === 2, "expected one recorded turn or a tool continuation");
    assert.equal(nativeBodies.length, turns, "recorded turns differ from the declaration");
    assert.ok(Array.isArray(first.input));
    const toolResult = nativeBodies[1] && (() => {
      const history = nativeBodies[1].input;
      assert.ok(Array.isArray(history));
      const output = object(history.at(-1));
      assert.equal(output.type, "function_call_output");
      assert.equal(typeof output.output, "string");
      return output.output;
    })();
    const validate = recordedStructuredValidator(first, config.responseFormat);
    directReplay = await startCheckedReplay();
    nativeReplay = await startCheckedReplay();
    const directToken = `direct-${randomUUID()}`;
    protect(directToken);
    const catalog = stringify({
      providers: { replay: { type: "openai", apiKeyEnv: "GATEWAY_CONFORMANCE_BACKEND_KEY", baseURL: nativeReplay.url + "/v1" } },
      models: { [publicModel]: { name: "Conformance", primary: { provider: "replay", model }, aliases: [routeAlias] } },
    });
    host = await startPlatformHost({ binaries, gateway, catalog, token, key, signal, tls });
    const publicURL = new URL("responses", host.url);
    evidence.publicPath = publicURL.pathname;
    evidence.publicTransport = publicURL.protocol.slice(0, -1);
    const refused = nativeReplay.activate(`${row.id}/refusals`, { responses: [], unary: false });
    const probes: Refusal[] = [];
    evidence.refusals = probes;
    execution.stage = "native-request";
    const dispatcher = responsesTLSAgent(tls.cert);
    try {
      await refusals(publicURL.href, token, { ...first, model: routeAlias }, signal, dispatcher, probes);
    } catch (error) {
      addRowErrors(execution, "native-request", [String(error)]);
    } finally {
      nativeReplay.deactivate();
      evidence.refusalNativeRequestCount = refused.requestCount;
      if (refused.requestCount) addRowErrors(execution, "native-request", ["refused public request reached native backend"]);
      await dispatcher.destroy();
    }
    if (!execution.errors.length) {
      const direct = await exchange("direct", directReplay, directReplay.url + "/v1/", directToken, model, directToken);
      const mounted = await exchange("mounted", nativeReplay, host.url, token, routeAlias, key);
      execution.stage = "sdk-outcome";
      assert.deepEqual(mounted, direct, "mounted SDK stream differs from the independent direct SDK observation");
    }

    async function startCheckedReplay() {
      const replay = await startReplayServer("openai", "127.0.0.1", (request, body) => {
        assert.ok(expectation, "unexpected native request outside a selected turn");
        assert.ok(request.socket instanceof TLSSocket && request.socket.encrypted, "expected HTTPS replay transport");
        checkResponsesReplayRequest(request, body, expectation.body, { host: new URL(replay.url).host, credential: expectation.credential, caller: token });
      }, tls);
      return replay;
    }

    async function exchange(mode: "direct" | "mounted", replay: ReplayServer, baseURL: string, credential: string, model: string, replayKey: string) {
      let request: Body = { ...first, model };
      const session = replay.activate(`${row.id}/${mode}`, fixture);
      const side = { transport: new URL(replay.url).protocol.slice(0, -1), sdkInvocations: 0, captures: [] as Capture[], native: session, credentialMatched: false };
      evidence[mode] = side;
      const observations = [];
      try {
        for (const [turn, expectedBody] of nativeBodies.entries()) {
          expectation = { body: expectedBody, credential: replayKey };
          execution.stage = "client-invocation";
          const input: DriverInput & { certificate: string } = { baseURL, token: credential, request, certificate: tls.certificate };
          const invocation = { invoked: false };
          const invocationOptions = { cwd: tools, input, signal, timeout: 20_000 };
          const stdout = await (row.driver === "openai-go"
            ? invokeClient(invocation, driverFile, ["responses"], invocationOptions)
            : invokeClient(invocation, process.execPath, ["--import", "tsx", join(tools, "gateway-responses-node.mts")], invocationOptions))
            .catch(error => {
              addRowErrors(execution, "native-request", replayRequestErrors(session));
              throw error;
            }).finally(() => {
              if (invocation.invoked) {
                side.sdkInvocations++;
                if (mode === "mounted") execution.invoked = true;
              }
            });
          const capture = JSON.parse(stdout) as Capture;
          side.captures.push(capture);
          execution.stage = "native-request";
          assert.deepEqual(replayRequestErrors(session), []);
          assert.equal(session.requestCount, turn + 1);
          expectation = undefined;
          execution.stage = "sdk-outcome";
          const observation = observeResponses(capture, row.driver);
          observations.push(observation);
          if (mode === "mounted") assert.equal(capture.final.model, publicModel);
          validate?.(capture.text);
          if (turn < nativeBodies.length - 1) {
            assert.ok(capture.call, "SDK did not observe the call required for continuation");
            assert.ok(Array.isArray(first.input));
            request = { ...first, model, input: [
              ...first.input,
              { type: "function_call", ...capture.call },
              { type: "function_call_output", call_id: capture.call.call_id, output: toolResult },
            ] };
          } else assert.equal(observation.type, "message", "last turn did not produce an SDK-observed text response");
        }
      } finally {
        expectation = undefined;
        replay.deactivate();
      }
      execution.stage = "native-request";
      assert.deepEqual(replayRequestErrors(session), []);
      assert.equal(session.requestCount, inputs.length);
      side.credentialMatched = true;
      assert.equal(new Set(side.captures.map(capture => capture.final.id)).size, side.captures.length, "response ID reused across turns");
      return observations;
    }
  } catch (error) {
    addRowErrors(execution, execution.stage, [String(error)]);
  } finally {
    try { await host?.close(); }
    catch (error) { addRowErrors(execution, "cleanup", [String(error)]); }
    for (const replay of [directReplay, nativeReplay]) {
      if (!replay) continue;
      try { await replay.close(); }
      catch (error) { addRowErrors(execution, "cleanup", [String(error)]); }
      addRowErrors(execution, "native-request", replay.stray);
    }
  }
  return (finished: Execution<Stage>) => save(artifact, { result: rowResult(row, finished), ...evidence });
}
