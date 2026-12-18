import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import type { IncomingMessage } from "node:http";
import { join } from "node:path";
import { TLSSocket } from "node:tls";
import { isDeepStrictEqual } from "node:util";
import Ajv, { type AnySchema } from "ajv";
import type { Agent } from "undici";
import { stringify } from "yaml";
import type { ResponseStreamEvent } from "openai/resources/responses/responses";
import { buildOutput, loadConfig, parseRequestSnapshots, type Config, type TestCase } from "./common.mts";
import type { DriverInput } from "./gateway-chat-client.mts";
import { rowResult, type Identity } from "./gateway-conformance-report.mts";
import { addRowErrors, invokeClient, type Execution } from "./gateway-matrix.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";
import { compareResponses, observeResponses, type ResponsesCapture, type ResponsesDriver, type ResponsesLeg } from "./gateway-responses-observation.mts";
import { type prepareResponsesReplayTLS, responsesTLSAgent } from "./gateway-responses-tls.mts";
import { loadReplayFixture, replayInputFiles, replayRequestErrors, startReplayServer, type ReplayServer, type ReplaySession } from "./replay.mts";

export const responsesAPI = "openai-responses";
export const responsesGoModule = "github.com/openai/openai-go/v4";
const responsesCases = [
  "simple-text", "tool-call", "structured-json-output",
  "parallel-tool-calls", "multi-tool-chain", "reasoning-text", "reasoning-tool-use",
  "structured-array-output", "structured-choice-output", "structured-json-property-names", "structured-json-raw-output",
] as const;
const routeAlias = "responses-conformance";
const publicModel = "public/conformance";
const nativePath = "/v1/responses";
const drivers = ["openai-go", "openai-node"] as const;
type Stage = "setup" | "client-invocation" | "native-request" | "sdk-outcome" | "cleanup";
type Body = Record<string, unknown>;

function object(value: unknown): Body {
  assert.ok(value && typeof value === "object" && !Array.isArray(value));
  return value as Body;
}

function omitPropertyNames(schema: Body): Body {
  const { propertyNames, properties, ...rest } = schema;
  if (propertyNames !== undefined) assert.equal(object(propertyNames).type, "string");
  return properties === undefined ? rest : {
    ...rest, properties: Object.fromEntries(Object.entries(object(properties)).map(([key, value]) => [key, omitPropertyNames(object(value))])),
  };
}

export async function recordedStructuredValidator(request: Body, declaration: Config["responseFormat"], normalizePropertyNames = false) {
  const output = buildOutput({ responseFormat: declaration });
  if (!output) {
    assert.equal(request.text, undefined, "undeclared structured Responses request");
    return;
  }
  assert.ok(request.text, "recorded structured output requires a native text format");
  const format = object(object(request.text).format);
  const declared = await output.responseFormat;
  assert.equal(declared?.type, "json");
  if (!declared.schema) {
    assert.deepEqual(format, { type: "json_object" });
    return (text: string) => { object(JSON.parse(text)); };
  }
  const schema = object(format.schema);
  assert.deepEqual(format, {
    type: "json_schema", strict: true, name: declared.name,
    schema: normalizePropertyNames ? omitPropertyNames(object(declared.schema)) : declared.schema,
    ...(declared.description !== undefined && { description: declared.description }),
  });
  assert.notEqual(schema.$async, true, "recorded Responses schema must be synchronous");
  const ajv = new Ajv();
  const native = ajv.compile(schema as AnySchema);
  const application = normalizePropertyNames ? ajv.compile(declared.schema as AnySchema) : native;
  return (text: string) => {
    const value: unknown = JSON.parse(text);
    assert.equal(native(value), true, "SDK output does not match the recorded request schema");
    assert.equal(application(value), true, "SDK output does not match the declared application schema");
  };
}

export function responsesRows(root: string, pins: Record<ResponsesDriver, string>) {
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

type Row = Identity & { driver: ResponsesDriver; tc: TestCase };

function history(body: Body) {
  assert.ok(Array.isArray(body.input), "expected recorded input items");
  return body.input.map(object);
}

export function continueResponses(request: Body, capture: ResponsesCapture, before: Body, after: Body): Body {
  const previous = history(before);
  const next = history(after);
  checkResponsesRequestBody(next.slice(0, previous.length), previous, "recorded continuation rewrites prior history");
  const added = next.slice(previous.length);
  const recordedCalls = added.filter(item => item.type === "function_call");
  assert.deepEqual(capture.calls.map(call => ({ type: "function_call", ...call })), recordedCalls,
    "SDK calls do not belong to this recorded turn");
  assert.ok(recordedCalls.length, "expected calls on a continuation turn");
  const results = new Map(added.filter(item => item.type === "function_call_output").map(item => {
    assert.equal(typeof item.output, "string", "expected a recorded string function result");
    return [item.call_id, item.output];
  }));
  assert.equal(results.size, capture.calls.length, "continuation result count differs from observed calls");
  const outputs = capture.calls.map(({ call_id }) => {
    assert.ok(results.has(call_id), "continuation result does not answer the observed call");
    return { type: "function_call_output", call_id, output: results.get(call_id) };
  });
  const observedItems = capture.final.output.map(item => {
    if (item.type === "reasoning") {
      const { type, id, summary, encrypted_content } = item;
      return { type, id, summary, ...(encrypted_content !== undefined && { encrypted_content }) };
    }
    assert.equal(item.type, "function_call", "unexpected item on a recorded tool continuation");
    const { type, call_id, name, arguments: args } = item;
    return { type, call_id, name, arguments: args };
  });
  return { ...request, input: [...history(request), ...observedItems, ...outputs] };
}

function collectOpaqueReasoning(value: unknown, values: Set<string>) {
  if (!value || typeof value !== "object") return;
  if ("encrypted_content" in value && typeof value.encrypted_content === "string" && value.encrypted_content) values.add(value.encrypted_content);
  for (const child of Object.values(value)) collectOpaqueReasoning(child, values);
}

export function redactResponsesEvidence(value: unknown, knownOpaque: ReadonlySet<string> = new Set()): unknown {
  return JSON.parse(JSON.stringify(value, (key, value: unknown) => {
    if (key === "encrypted_content" && value != null) return "<redacted>";
    return typeof value === "string" ? redactKnownReasoning(value, knownOpaque) : value;
  }));
}

function redactKnownReasoning(message: string, values: ReadonlySet<string>) {
  for (const value of values) message = message.replaceAll(value, "<redacted>");
  return message;
}

export function redactResponsesReplay(session: ReplaySession) {
  return {
    ...session,
    requests: session.requests.map(({ bodyJSON, ...request }) => ({
      ...request, body: redactResponsesEvidence(request.body),
      bodyJSON: JSON.stringify(redactResponsesEvidence(JSON.parse(bodyJSON))),
    })),
  };
}

export function checkResponsesRequestBody(actual: unknown, expected: unknown, message: string) {
  if (!isDeepStrictEqual(actual, expected)) assert.fail(message);
}

function directNativeRequest(body: Body, precedingTape?: Buffer): Body {
  const input = history(body);
  if (!input.some(item => item.type === "reasoning")) return body;
  assert.ok(precedingTape, "reasoning history has no preceding tape");
  const events = precedingTape.toString("utf8").trimEnd().split("\n").map(line => JSON.parse(line) as ResponseStreamEvent);
  return { ...body, input: input.map(item => {
    if (item.type !== "reasoning") return item;
    const done = events.find(event => event.type === "response.output_item.done" && event.item.id === item.id);
    const terminal = events.at(-1);
    assert.ok(done?.type === "response.output_item.done" && done.item.type === "reasoning");
    assert.equal(terminal?.type, "response.completed");
    const final = terminal.response.output.find(output => output.id === item.id);
    assert.ok(final?.type === "reasoning" && final.encrypted_content && done.item.encrypted_content);
    assert.equal(item.encrypted_content === done.item.encrypted_content, true, "recorded reasoning continuation does not match item.done");
    assert.deepEqual(item.summary, final.summary, "recorded reasoning history summary differs from the completed item");
    return { ...item, encrypted_content: final.encrypted_content };
  }) };
}

export function responsesNativeRequests(bodies: Body[], tapes: Buffer[]) {
  return {
    direct: bodies.map((body, i) => directNativeRequest(body, tapes[i - 1])),
    mounted: bodies.map(body => !body.reasoning ? body : {
      ...body,
      include: ["reasoning.encrypted_content"],
      input: history(body).filter(item => item.type !== "reasoning"),
    }),
  };
}

export function checkResponsesReplayRequest(
  request: Pick<IncomingMessage, "method" | "url" | "headers">, body: Buffer, expectedBody: Body,
  { host, credential, caller }: { host: string; credential: string; caller: string },
) {
  assert.ok(request.method === "POST", "unexpected native Responses method");
  assert.ok(request.url === nativePath, "unexpected native Responses path");
  assert.ok(request.headers.host === host, "unexpected native Responses host");
  assert.equal(request.headers.authorization === `Bearer ${credential}`, true, "wrong replay credential role");
  assert.ok(!Object.values(request.headers).some(value => String(value).includes(caller)), "caller token reached native backend");
  assert.ok(request.headers["content-type"]?.split(";", 1)[0] === "application/json", "unexpected native Responses content type");
  let actual: unknown;
  try { actual = JSON.parse(body.toString("utf8")); }
  catch { assert.fail("invalid native Responses JSON request"); }
  checkResponsesRequestBody(actual, expectedBody, "native Responses request body differs from the recorded snapshot");
}

export function responsesStrayErrors(replay: Pick<ReplayServer, "stray">) {
  return replay.stray.length ? [`unexpected native Responses requests outside replay turn: ${replay.stray.length}`] : [];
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
  const started = performance.now();
  const evidence: Record<string, unknown> = {};
  const key = `backend-${randomUUID()}`;
  const token = `glsa_${randomUUID()}`;
  protect(key);
  protect(token);
  let expectation: { body: Body; credential: string } | undefined;
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  let directReplay: ReplayServer | undefined;
  let nativeReplay: ReplayServer | undefined;
  const opaqueReasoning = new Set<string>();
  const safeError = (error: unknown) => redactKnownReasoning(String(error), opaqueReasoning);
  try {
    const config = loadConfig(row.tc.dir);
    const fixture = loadReplayFixture(row.tc);
    const inputs = replayInputFiles(row.tc.dir);
    const snapshots = parseRequestSnapshots(readFileSync(join(row.tc.dir, "expected-requests.jsonl"), "utf8"));
    assert.equal(snapshots.length, inputs.length);
    assert.ok(!fixture.unary && inputs.every(input => input.endsWith(".chunks.txt")));
    const tapes = inputs.map(name => readFileSync(join(row.tc.dir, name)));
    for (const tape of tapes) {
      for (const line of tape.toString("utf8").trimEnd().split("\n")) collectOpaqueReasoning(JSON.parse(line), opaqueReasoning);
    }
    evidence.inputs = inputs.map((name, i) => ({ name, sha256: createHash("sha256").update(tapes[i]).digest("hex") }));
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
    assert.equal(nativeBodies.length, turns, "recorded turns differ from the declaration");
    const normalizePropertyNames = row.scenario === "structured-json-property-names";
    const validate = await recordedStructuredValidator(first, config.responseFormat, normalizePropertyNames);
    const nativeRequests = responsesNativeRequests(nativeBodies, tapes);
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
      addRowErrors(execution, "native-request", [safeError(error)]);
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
      compareResponses(mounted, direct);
    }

    async function startCheckedReplay() {
      const replay = await startReplayServer("openai", "127.0.0.1", (request, body) => {
        assert.ok(expectation, "unexpected native request outside a selected turn");
        assert.ok(request.socket instanceof TLSSocket && request.socket.encrypted, "expected HTTPS replay transport");
        checkResponsesReplayRequest(request, body, expectation.body, { host: new URL(replay.url).host, credential: expectation.credential, caller: token });
      }, tls);
      return replay;
    }

    async function exchange(mode: ResponsesLeg, replay: ReplayServer, baseURL: string, credential: string, model: string, replayKey: string) {
      let request: Body = { ...first, model };
      if (mode === "mounted" && normalizePropertyNames) {
        const text = object(first.text);
        request.text = { ...text, format: { ...object(text.format), schema: config.responseFormat?.schema } };
      }
      const expectedBodies = nativeRequests[mode];
      const session = replay.activate(`${row.id}/${mode}`, fixture);
      const side = {
        transport: new URL(replay.url).protocol.slice(0, -1), sdkInvocations: 0, captures: [] as ResponsesCapture[],
        sdkRequestChecks: [] as boolean[], credentialMatched: false,
        get native() { return redactResponsesReplay(session); },
      };
      evidence[mode] = side;
      const observations = [];
      try {
        for (const [turn, expectedBody] of nativeBodies.entries()) {
          expectation = { body: expectedBodies[turn], credential: replayKey };
          execution.stage = "client-invocation";
          const input: DriverInput & { certificate: string } = { baseURL, token: credential, request, certificate: tls.certificate };
          const invocation = { invoked: false };
          const invocationOptions = { cwd: tools, input, signal, timeout: 20_000 };
          const stdout = await (row.driver === "openai-go"
            ? invokeClient(invocation, driverFile, ["responses"], invocationOptions)
            : invokeClient(invocation, process.execPath, ["--import", "tsx", join(tools, "gateway-responses-node.mts")], invocationOptions))
            .catch(error => {
              addRowErrors(execution, "native-request", replayRequestErrors(session).map(safeError));
              throw error;
            }).finally(() => {
              if (invocation.invoked) {
                side.sdkInvocations++;
                if (mode === "mounted") execution.invoked = true;
              }
            });
          const { sentRequest, ...capture } = JSON.parse(stdout) as ResponsesCapture & { sentRequest: unknown };
          side.captures.push(capture);
          execution.stage = "native-request";
          assert.deepEqual(replayRequestErrors(session), []);
          assert.equal(session.requestCount, turn + 1);
          expectation = undefined;
          execution.stage = "sdk-outcome";
          checkResponsesRequestBody(sentRequest, request, "SDK did not send the requested Responses body");
          side.sdkRequestChecks.push(true);
          const observation = observeResponses(capture, row.driver, mode);
          observations.push(observation);
          if (mode === "mounted") assert.equal(capture.final.model, publicModel);
          validate?.(capture.text);
          if (turn < nativeBodies.length - 1) {
            request = continueResponses(request, capture, expectedBody, nativeBodies[turn + 1]);
          } else {
            assert.ok(capture.text && !capture.calls.length, "last turn did not produce an SDK-observed text response");
          }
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
    addRowErrors(execution, execution.stage, [safeError(error)]);
  } finally {
    try { await host?.close(); }
    catch (error) { addRowErrors(execution, "cleanup", [safeError(error)]); }
    for (const replay of [directReplay, nativeReplay]) {
      if (!replay) continue;
      try { await replay.close(); }
      catch (error) { addRowErrors(execution, "cleanup", [safeError(error)]); }
      addRowErrors(execution, "native-request", responsesStrayErrors(replay));
    }
  }
  evidence.timings = { totalMs: performance.now() - started };
  return (finished: Execution<Stage>) => save(artifact, redactResponsesEvidence({ result: rowResult(row, finished), ...evidence }, opaqueReasoning));
}
