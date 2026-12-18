import assert from "node:assert/strict";
import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import nodeProcess from "node:process";
import { fileURLToPath } from "node:url";
import { after, before, describe, it } from "node:test";
import {
  createGateway,
  GatewayInvalidRequestError,
  GatewayModelNotFoundError,
} from "@ai-sdk/gateway";
import type { LanguageModelV4CallOptions, LanguageModelV4StreamPart } from "@ai-sdk/provider";
import { parseJsonEventStream, safeValidateTypes } from "@ai-sdk/provider-utils";
import { buildGoClientCapture, captureGoClient } from "./go-client-capture";
import { fileInputGoldenCase } from "./request-cases";
import { validateStreamEvent, validateUnarySuccess } from "./schema";
import { generateText, Output, isToolUIPart, jsonSchema, readUIMessageStream, simulateReadableStream, stepCountIs, streamText, tool, uiMessageChunkSchema, wrapLanguageModel, type UIMessage } from "ai";
import packageManifest from "./package.json" with { type: "json" };
import { buildMessages, buildOutput, buildStreamTextOptions, buildTools, loadConfig, mockId, normalizeRequestSnapshot, orderFixtureMockResult, parseRequestSnapshots, requestSnapshotForComparison } from "../../../test/conformance/tools/common.mts";

const TEST_DIR = dirname(fileURLToPath(import.meta.url));
const SERVER_DIR = resolve(TEST_DIR, "testserver");
const POLL_INTERVAL_MS = 10;
const POLL_TIMEOUT_MS = 15_000;
const CONFORMANCE_DEFAULT_PROMPT = "test";

let serverProcess: ChildProcess | undefined;
let temporaryDirectory: string;
let baseURL: string;
let goClientBinary: string;

async function waitFor<T>(load: () => Promise<T | undefined>, timeoutMs = POLL_TIMEOUT_MS): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const value = await load();
    if (value !== undefined) return value;
    await new Promise((resolve) => setTimeout(resolve, POLL_INTERVAL_MS));
  }
  throw new Error(`condition not met within ${timeoutMs}ms`);
}

async function startServer(): Promise<string> {
  temporaryDirectory = mkdtempSync(join(tmpdir(), "providerwire-v4-"));
  const binary = join(temporaryDirectory, "testserver");
  execFileSync("go", ["build", "-o", binary, "."], {
    cwd: SERVER_DIR,
    stdio: "pipe",
    env: {
      ...nodeProcess.env,
      GOFLAGS: `${nodeProcess.env.GOFLAGS ? `${nodeProcess.env.GOFLAGS} ` : ""}-mod=readonly`,
    },
  });

  const process = spawn(binary, [], { cwd: SERVER_DIR, stdio: ["ignore", "pipe", "pipe"], env: { ...nodeProcess.env, PROVIDERWIRE_RECORDED_USAGE_DIR: resolve(TEST_DIR, "../../../test/conformance/anthropic/recorded") } });
  serverProcess = process;
  let stdout = "";
  let stderr = "";
  process.stdout?.on("data", (chunk: Buffer) => { stdout += chunk.toString(); });
  process.stderr?.on("data", (chunk: Buffer) => { stderr += chunk.toString(); });

  const port = await waitFor(async () => {
    if (process.exitCode !== null) {
      throw new Error(`test server exited with code ${process.exitCode}: ${stderr}`);
    }
    const match = stdout.match(/PORT=(\d+)/);
    return match ? Number.parseInt(match[1], 10) : undefined;
  });
  const url = `http://127.0.0.1:${port}`;
  await waitFor(async () => {
    try {
      return (await fetch(`${url}/health`)).ok ? true : undefined;
    } catch {
      return undefined;
    }
  });
  return url;
}

async function stopServer(): Promise<void> {
  const process = serverProcess;
  if (process && process.exitCode === null) {
    process.kill("SIGTERM");
    await new Promise<void>((resolveStop) => {
      const timeout = setTimeout(() => {
        process.kill("SIGKILL");
        resolveStop();
      }, 5_000);
      process.once("exit", () => {
        clearTimeout(timeout);
        resolveStop();
      });
    });
  }
  if (temporaryDirectory) rmSync(temporaryDirectory, { recursive: true, force: true });
}

function model(modelID: string) {
  return createGateway({
    apiKey: "runtime-test-key",
    baseURL: `${baseURL}/providerwire-v4`,
  })(modelID);
}

function reasoningModel() {
  return createGateway({
    apiKey: "test",
    baseURL: `${baseURL}/function-tools`,
    headers: { "x-access-token": "function-test-token" },
  })("reasoning");
}

type RuntimeStats = {
  executionFailures: number;
  successCalls: number;
  streamCalls: number;
  blockingCalls: number;
  streamBlockingCalls: number;
  cancellations: number;
};

async function stats(): Promise<RuntimeStats> {
  const response = await fetch(`${baseURL}/providerwire-v4/stats`);
  assert.equal(response.ok, true);
  return await response.json() as RuntimeStats;
}

async function collect(stream: ReadableStream<LanguageModelV4StreamPart>): Promise<LanguageModelV4StreamPart[]> {
  const reader = stream.getReader();
  const parts: LanguageModelV4StreamPart[] = [];
  for (;;) {
    const result = await reader.read();
    if (result.done) return parts;
    parts.push(result.value);
  }
}

before(async () => { baseURL = await startServer(); goClientBinary = buildGoClientCapture(temporaryDirectory); });
after(async () => { await stopServer(); });

describe("opaque native options through the production handler", () => {
  it("preserves omitted output-token limits in direct and fallback calls from both clients", async () => {
    const prompt: LanguageModelV4CallOptions["prompt"] = [{ role: "user", content: [{ type: "text", text: "hello" }] }];
    for (const modelID of ["success", "mapped-fallback"]) {
      const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })(modelID);
      for (const mode of ["generate", "stream"] as const) {
        for (const language of ["typescript", "go"] as const) {
          if (language === "go") {
            const result = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID, mode, options: { prompt } });
            assert.equal(result.error, undefined);
            if (mode === "generate") assert.equal(result.result.finishReason.unified, "stop");
            else {
              assert.equal(result.parts.at(-1).type, "finish");
              assert.equal(result.parts.filter((part: { type: string }) => part.type === "finish").length, 1);
              assert.ok(result.parts.every((part: { type: string }) => part.type !== "error"));
            }
          } else if (mode === "generate") {
            assert.equal((await client.doGenerate({ prompt })).finishReason.unified, "stop");
          } else {
            const parts = await collect((await client.doStream({ prompt })).stream);
            assert.equal(parts.at(-1)?.type, "finish");
            assert.equal(parts.filter(part => part.type === "finish").length, 1);
            assert.ok(parts.every(part => part.type !== "error"));
          }
          const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
          assert.equal(Object.hasOwn(captured, "maxOutputTokens"), false, `${modelID}/${language}/${mode}`);
          assert.deepEqual(captured.prompt, prompt);
        }
      }
      const unary = await generateText({ model: client, prompt: "hello", maxRetries: 0 });
      assert.equal(unary.text, "hello from Go");
      assert.equal(unary.finishReason, "stop");
      const unaryOptions = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
      assert.equal(Object.hasOwn(unaryOptions, "maxOutputTokens"), false);
      assert.equal(unaryOptions.headers["user-agent"].split(/\s/, 1)[0], `ai/${packageManifest.dependencies.ai}`);
      const streaming = streamText({ model: client, prompt: "hello", maxRetries: 0 });
      assert.equal(await streaming.text, "hello from Go stream");
      assert.equal(await streaming.finishReason, "stop");
      const streamOptions = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
      assert.equal(Object.hasOwn(streamOptions, "maxOutputTokens"), false);
    }
  });

  it("preserves registered file arms and presence through direct and fallback mapping in both clients", async () => {
    for (const request of await fileInputGoldenCase.capture()) {
      const mode = request.streaming ? "stream" : "generate";
      const options = request.body as LanguageModelV4CallOptions;
      let direct: unknown;
      for (const modelID of ["success", "mapped-fallback"]) {
        for (const language of ["typescript", "go"]) {
          if (language === "go") {
            const result = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID, mode, options });
            assert.equal(result.error, undefined);
            assert.ok(!(result.parts ?? []).some((part: { type: string }) => part.type === "error"));
          } else {
            const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })(modelID);
            if (mode === "generate") await client.doGenerate(options);
            else assert.ok(!(await collect((await client.doStream(options)).stream)).some(part => part.type === "error"));
          }
          const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
          if (direct === undefined) direct = captured;
          else assert.deepEqual(captured, direct, `${modelID}/${language}/${mode}`);
          const files = captured.prompt[0].content;
          assert.deepEqual(files.map((part: any) => part.data.type), ["data", "data", "url", "reference", "text"]);
          assert.deepEqual(files.map((part: any) => part.filename), ["bytes.bin", "", undefined, undefined, ""]);
          assert.equal(files[1].data.data, "");
          assert.equal(files[4].data.text, "");
          const results = captured.prompt[2].content[0].output.value;
          assert.deepEqual(results.map((part: any) => part.data.type), ["data", "data", "url", "reference", "text"]);
          assert.deepEqual(results.map((part: any) => part.filename), ["result.bin", "", undefined, undefined, ""]);
        }
      }
    }
  });

  it("preserves every supported scope in both independent clients and modes", async () => {
    const providerOptionsFor = (scope: string) => ({ futureNamespace: { scope, model: "ordinary", type: "ordinary", nested: { null: null, false: false, zero: 0, empty: "", array: [], object: {} } }, empty: {}, FutureNamespace: { case: true } });
    const scoped = {
      call: providerOptionsFor("call"), functionTool: providerOptionsFor("function-tool"),
      system: providerOptionsFor("system"), user: providerOptionsFor("user"),
      text: providerOptionsFor("text"), file: providerOptionsFor("file"),
      reasoning: providerOptionsFor("reasoning"), toolCall: providerOptionsFor("tool-call"),
      toolResult: providerOptionsFor("tool-result"), resultFile: providerOptionsFor("result-file"),
    };
    const options: LanguageModelV4CallOptions = {
      providerOptions: scoped.call,
      tools: [{ type: "function", name: "lookup", inputSchema: {}, providerOptions: scoped.functionTool }, { type: "function", name: "optionless", inputSchema: {} }],
      prompt: [
        { role: "system", content: "system", providerOptions: scoped.system },
        { role: "user", providerOptions: scoped.user, content: [
          { type: "text", text: "hi", providerOptions: scoped.text },
          { type: "file", mediaType: "application/pdf", data: { type: "data", data: "" }, providerOptions: scoped.file },
          { type: "text", text: "optionless" },
        ] },
        { role: "assistant", content: [
          { type: "reasoning", text: "thought", providerOptions: scoped.reasoning },
          { type: "tool-call", toolCallId: "call", toolName: "lookup", input: {}, providerOptions: scoped.toolCall },
        ] },
        { role: "tool", content: [{ type: "tool-result", toolCallId: "call", toolName: "lookup", providerOptions: scoped.toolResult, output: { type: "content", value: [
          { type: "file", mediaType: "application/pdf", data: { type: "data", data: "" }, providerOptions: scoped.resultFile },
          { type: "file", mediaType: "application/pdf", data: { type: "data", data: "" } },
        ] } }] },
      ],
    };
    const original = JSON.stringify(options);
    for (const modelID of ["success", "mapped-fallback"]) {
      const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })(modelID);
      for (const mode of ["generate", "stream"] as const) {
        for (const language of ["typescript", "go"] as const) {
          if (language === "go") {
            const result = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID, mode, options });
            assert.equal(result.error, undefined);
            if (mode === "stream") {
              assert.equal(result.canceled, false);
              assert.equal(result.parts.filter((part: { type: string }) => part.type === "finish").length, 1);
              assert.equal(result.parts.at(-1).type, "finish");
              assert.ok(result.parts.every((part: { type: string }) => part.type !== "error"));
            }
          } else if (mode === "generate") await client.doGenerate(options);
          else {
            const parts = await collect((await client.doStream(options)).stream);
            assert.equal(parts.filter(part => part.type === "finish").length, 1);
            assert.equal(parts.at(-1)?.type, "finish");
            assert.ok(parts.every(part => part.type !== "error"));
          }
          const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
          assert.deepEqual({
            call: captured.providerOptions, functionTool: captured.tools[0].providerOptions,
            system: captured.prompt[0].providerOptions, user: captured.prompt[1].providerOptions,
            text: captured.prompt[1].content[0].providerOptions, file: captured.prompt[1].content[1].providerOptions,
            reasoning: captured.prompt[2].content[0].providerOptions, toolCall: captured.prompt[2].content[1].providerOptions,
            toolResult: captured.prompt[3].content[0].providerOptions, resultFile: captured.prompt[3].content[0].output.value[0].providerOptions,
          }, scoped, `${modelID}/${language}/${mode}`);
          assert.equal(captured.tools[1].providerOptions, undefined);
          assert.equal(captured.prompt[1].content[2].providerOptions, undefined);
          assert.equal(captured.prompt[3].content[0].output.value[1].providerOptions, undefined);
        }
        assert.equal(JSON.stringify(options), original);
      }
    }
  });
});

describe("synthetic generated media through the authenticated real handler", () => {
  it("preserves files in both registered clients and strict raw schemas", async () => {
    const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })("generated-files");
    const config = { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "generated-files", options: { prompt: [] } };
    const first = await client.doGenerate({ prompt: [] });
    const goFirst = await captureGoClient(goClientBinary, { ...config, mode: "generate" });
    assert.equal(goFirst.error, undefined);
    const content = goFirst.result.content.map((part: any, i: number) => goFirst.contentMetadata[i] === null ? part : { ...part, providerMetadata: goFirst.contentMetadata[i] });
    assert.deepEqual(content, first.content);
    assert.deepEqual(first.content.map((part: any) => part.data), [
      { type: "data", data: "" }, { type: "data", data: "AQID" },
      { type: "url", url: "opaque:generated", originalUrl: "opaque:Original?token=application" },
    ]);
    assert.equal(validateUnarySuccess(first.response!.body), true, JSON.stringify(validateUnarySuccess.errors));
    const streamed = await client.doStream({ prompt: [] });
    const parts = await collect(streamed.stream);
    const goStream = await captureGoClient(goClientBinary, { ...config, mode: "stream" });
    assert.equal(goStream.error, undefined);
    const goParts = goStream.parts.map((part: any, i: number) => goStream.partMetadata[i] === null ? part : { ...part, providerMetadata: goStream.partMetadata[i] });
    assert.deepEqual(goParts.slice(1), parts.slice(1));
    assert.deepEqual(parts.filter(part => part.type === "file"), first.content);
    for (const part of parts) assert.equal(validateStreamEvent(part), true, JSON.stringify(validateStreamEvent.errors));
  });
});

describe("reasoning continuation through the authenticated real handler", () => {
  it("admits pinned-client reasoning history and matches independent file data/URL/usage in both modes", async () => {
    const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    const prompt: LanguageModelV4CallOptions["prompt"] = [{ role: "assistant" as const, content: [
      { type: "reasoning" as const, text: "", providerOptions: { anthropic: { signature: "" } } },
      { type: "reasoning-file" as const, mediaType: "image/png", data: { type: "data" as const, data: new Uint8Array([]) }, providerOptions: { openai: { itemId: "r", reasoningEncryptedContent: null } } },
      { type: "reasoning-file" as const, mediaType: "image/png", data: { type: "url" as const, url: new URL("https://example.test/input") } },
    ] }];
    const goPrompt = [{ role: "assistant", content: [
      { type: "reasoning", text: "", providerOptions: { anthropic: { signature: "" } } },
      { type: "reasoning-file", mediaType: "image/png", data: { type: "data", data: "" }, providerOptions: { openai: { itemId: "r", reasoningEncryptedContent: null } } },
      { type: "reasoning-file", mediaType: "image/png", data: { type: "url", url: "https://example.test/input" } },
    ] }];
    const config = { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "reasoning-files", options: { prompt: goPrompt } };
    const first = await client("reasoning-files").doGenerate({ prompt });
    const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
    // CallOptions' diagnostic JSON omits zero text; the mapper's required
    // wire-field presence is asserted by the successful strict admission.
    assert.equal(captured.prompt[0].content[0].text ?? "", "");
    assert.deepEqual(captured.prompt[0].content[0].providerOptions, goPrompt[0].content[0].providerOptions);
    assert.deepEqual(captured.prompt[0].content.slice(1), goPrompt[0].content.slice(1));
    const goFirst = await captureGoClient(goClientBinary, { ...config, mode: "generate" });
    assert.equal(goFirst.error, undefined);
    const capturedContent = goFirst.result.content.map((part: any, index: number) => goFirst.contentMetadata[index] === null ? part : { ...part, providerMetadata: goFirst.contentMetadata[index] });
    assert.deepEqual(capturedContent, first.content);
    assert.deepEqual(goFirst.result.usage, first.usage);
    assert.deepEqual(first.content.map(part => part.type === "reasoning-file" ? part.data : null), [
      { type: "data", data: "" }, { type: "data", data: "AQID" }, { type: "url", url: "https://example.test/reasoning" },
    ]);
    const stream = await client("reasoning-files").doStream({ prompt });
    const tsParts = await collect(stream.stream);
    const goStream = await captureGoClient(goClientBinary, { ...config, mode: "stream" });
    assert.equal(goStream.error, undefined);
    const capturedParts = goStream.parts.map((part: any, index: number) => goStream.partMetadata[index] === null ? part : { ...part, providerMetadata: goStream.partMetadata[index] });
    assert.equal(capturedParts[0].type, "stream-start");
    assert.deepEqual(tsParts[0], { type: "stream-start", warnings: [] });
    assert.deepEqual(capturedParts.slice(1), tsParts.slice(1));
    assert.deepEqual(tsParts.filter(part => part.type === "reasoning-file"), first.content);
  });

  it("accepts paid unary reasoning with default retries and one provider invocation", async () => {
    const before = await stats();
    const result = await generateText({ model: reasoningModel(), prompt: "think" });
    assert.equal((await stats()).successCalls - before.successCalls, 1);
    const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
    assert.equal(Object.hasOwn(captured, "maxOutputTokens"), false);
    assert.equal(captured.headers["user-agent"].split(/\s/, 1)[0], `ai/${packageManifest.dependencies.ai}`);
    assert.equal(result.reasoning.length, 1);
    assert.deepEqual(result.reasoning[0].providerMetadata, { anthropic: { signature: "end-signature" } });
  });

  it("keeps concurrent reasoning separate, replaces final metadata and replays assembled history", async () => {
    const result = streamText({ model: model("reasoning"), prompt: "think" });
    const response = await result.response;
    assert.equal(await result.text, "answer");
    const reasoning = (await result.reasoning).filter(part => part.type === "reasoning");
    assert.deepEqual(reasoning.map(part => part.text), ["first ", "second"]);
    assert.deepEqual(reasoning.map(part => part.providerMetadata), [
      { openai: { itemId: "final", reasoningEncryptedContent: "opaque" } },
      { anthropic: { signature: "end-signature" } },
    ]);
    await generateText({ model: reasoningModel(), messages: response.messages });
    const options = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
    const parts = options.prompt[0].content.filter((part: any) => part.type === "reasoning");
    assert.deepEqual(parts.map((part: any) => part.providerOptions), reasoning.map(part => part.providerMetadata));
    assert.deepEqual(parts.map((part: any) => part.text), ["first ", "second"]);
    const raw = await model("reasoning").doStream({ prompt: [] });
    const rawParts = await collect(raw.stream);
    assert.equal(rawParts.filter(part => part.type === "reasoning-start" && part.id === "1").length, 1);
    assert.equal(rawParts.filter(part => part.type === "text-start" && part.id === "1").length, 1);
  });
});

describe("sources through the authenticated handler", () => {
  it("preserves native URL/document IDs and display in both clients", async () => {
    const client = createGateway({apiKey:"test",baseURL:`${baseURL}/function-tools`,headers:{"x-access-token":"function-test-token"}})("sources");
    const options = {prompt:[]};
    const expected = [
      {type:"source",sourceType:"url",id:"backend-secret",url:"https://example.com",title:"URL"},
      {type:"source",sourceType:"document",id:"backend-secret",mediaType:"text/plain",title:"",providerMetadata:{anthropic:{startPageNumber:1,endPageNumber:2,citedText:"private"}}},
      {type:"source",sourceType:"document",id:"file-native",mediaType:"application/octet-stream",title:"file-private",filename:"file-private",providerMetadata:{openai:{type:"file_path",fileId:"file-private",index:0}}},
    ];
    assert.deepEqual((await client.doGenerate(options)).content, expected);
    assert.deepEqual((await collect((await client.doStream(options)).stream)).filter(p=>p.type==="source"),expected);
    const config={baseURL:`${baseURL}/function-tools`,accessToken:"function-test-token",modelID:"sources",options};
    const unary=await captureGoClient(goClientBinary,{...config,mode:"generate"});
    assert.equal(unary.error,undefined);
    const normalized=unary.result.content.map((p:any)=>({...p,title:p.title??"",text:undefined}));
    assert.deepEqual(normalized,expected.map(p=>({...p,text:undefined})));
    const stream=await captureGoClient(goClientBinary,{...config,mode:"stream"});
    assert.equal(stream.error,undefined);
    const sources=stream.parts.filter((p:any)=>p.type==="source").map((p:any)=>({...p,title:p.title??""}));
    assert.deepEqual(sources,expected);
  });
});

describe("citations and text-encoded tool input through the authenticated handler", () => {
  it("preserves the target fields and message-start custom parts through both clients", async () => {
    const expected = [
      { source: { type: "source", sourceType: "url", id: "u", url: "https://example.com" }, startIndex: 0, endIndex: 6 },
      { source: { type: "source", sourceType: "document", id: "", mediaType: "text/plain", title: "", providerMetadata: {} }, citedText: "" },
    ];
    const wire = (streaming: boolean) => fetch(`${baseURL}/function-tools/language-model`, { method: "POST", headers: { "content-type": "application/json", "x-access-token": "function-test-token", "ai-language-model-specification-version": "4", "ai-language-model-id": "citations", "ai-language-model-streaming": String(streaming) }, body: JSON.stringify({ prompt: [], reasoning: "max" }) });
    const rawUnary = await (await wire(false)).json();
    assert.equal(validateUnarySuccess(rawUnary), true, JSON.stringify(validateUnarySuccess.errors));
    const frames = (await (await wire(true)).text()).split("\n\n").filter(Boolean).map(frame => JSON.parse(frame.slice("data: ".length)));
    for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
    const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })("citations");
    const options: LanguageModelV4CallOptions = { prompt: [], reasoning: "max" };
    const unary = await client.doGenerate(options);
    const parts = await collect((await client.doStream(options)).stream);
    const config = { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "citations", options };
    const goUnary = await captureGoClient(goClientBinary, { ...config, mode: "generate" });
    const goStream = await captureGoClient(goClientBinary, { ...config, mode: "stream" });
    assert.equal(goUnary.error, undefined);
    assert.equal(goStream.error, undefined);
    for (const content of [rawUnary.content, unary.content, goUnary.result.content]) assert.deepEqual(content[0].citations, expected);
    for (const stream of [frames, parts, goStream.parts]) {
      assert.deepEqual(stream.find((part: any) => part.type === "text-end").citations, expected);
      assert.equal(stream.find((part: any) => part.type === "tool-input-start").inputEncoding, "text");
      assert.equal(stream.find((part: any) => part.type === "tool-input-delta").delta, "SELECT \"value\"\n");
      assert.equal(stream.find((part: any) => part.type === "custom").kind, "anthropic.message_start");
      assert.equal(stream.at(-1).type, "finish");
    }
  });
});

describe("custom content through the authenticated handler", () => {
  const expected = [
    { type: "custom", kind: "openai.compaction", providerMetadata: { openai: { type: "compaction", itemId: "cmp_1", encryptedContent: "ENC", nested: { none: null, no: false, zero: 0, empty: "" } } } },
    { type: "custom", kind: "anthropic.fallback", providerMetadata: { anthropic: { type: "fallback", from: { model: "a" }, to: { model: "b" } } } },
    { type: "custom", kind: "example.future_block" },
    { type: "custom", kind: "example.empty", providerMetadata: {} },
  ];
  const gateway = (modelID: string) => createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })(modelID);
  const normalize = (part: any) => ({ type: part.type, kind: part.kind, providerMetadata: part.providerMetadata === undefined || Object.keys(part.providerMetadata).length === 0 ? undefined : part.providerMetadata });

  it("delivers unary and streamed custom content to both clients unchanged", async () => {
    const wire = (streaming: boolean) => fetch(`${baseURL}/function-tools/language-model`, { method: "POST", headers: { "content-type": "application/json", "x-access-token": "function-test-token", "ai-language-model-specification-version": "4", "ai-language-model-id": "custom", "ai-language-model-streaming": String(streaming) }, body: JSON.stringify({ prompt: [] }) });
    const rawUnary = await (await wire(false)).json();
    assert.equal(validateUnarySuccess(rawUnary), true, JSON.stringify(validateUnarySuccess.errors));
    assert.deepEqual(rawUnary.content.filter((part: any) => part.type === "custom"), expected);
    const rawFrames = (await (await wire(true)).text()).split("\n\n").filter(Boolean).map((frame) => JSON.parse(frame.slice("data: ".length)));
    for (const frame of rawFrames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
    assert.deepEqual(rawFrames.filter((part: any) => part.type === "custom"), expected);
    const responseMetadata = rawFrames.findIndex((part: any) => part.type === "response-metadata");
    assert.equal(rawFrames[responseMetadata + 1].kind, "openai.compaction");

    const config = { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "custom", options: { prompt: [] } };
    const tsUnary = (await gateway("custom").doGenerate({ prompt: [] })).content.filter((part) => part.type === "custom");
    const tsStream = (await collect((await gateway("custom").doStream({ prompt: [] })).stream)).filter((part) => part.type === "custom");
    const goUnary = (await captureGoClient(goClientBinary, { ...config, mode: "generate" })).result.content.filter((part: any) => part.type === "custom");
    const goStream = (await captureGoClient(goClientBinary, { ...config, mode: "stream" })).parts.filter((part: any) => part.type === "custom");
    const want = expected.map(normalize);
    for (const got of [tsUnary, tsStream, goUnary, goStream]) assert.deepEqual(got.map(normalize), want);
    assert.deepEqual(tsUnary, expected);
    assert.deepEqual(tsStream, expected);
  });

  it("does not retry a paid custom success or an unsupported-functionality rejection", async () => {
    const before = await stats();
    const success = await generateText({ model: gateway("custom"), prompt: "hello" });
    assert.equal(success.text, "answer");
    assert.equal((await stats()).successCalls - before.successCalls, 1);

    const rejectedBefore = await stats();
    await assert.rejects(generateText({ model: gateway("unsupported-functionality"), prompt: "hello", maxRetries: 2 }), (error: unknown) => {
      const cause = (error as { lastError?: unknown }).lastError ?? error;
      assert.equal(GatewayInvalidRequestError.isInstance(cause), true);
      return true;
    });
    assert.equal((await stats()).successCalls - rejectedBefore.successCalls, 1);

    for (const mode of ["generate", "stream"]) {
      const goBefore = await stats();
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "unsupported-functionality", mode, options: { prompt: [] } });
      assert.ok(go.error !== undefined || (go.parts ?? []).some((part: any) => part.type === "error"), mode);
      assert.equal((await stats()).successCalls - goBefore.successCalls, 1);
    }
  });
});

describe("native response values through the real handler", () => {
  for (const [name, identity] of Object.entries({
    "native-values": { id: "native-response", modelId: "native model ☃ /", timestamp: "2026-09-30T12:00:00.123Z" },
    "native-empty": {}, "native-partial": { id: "native-response" }, "native-absent": undefined,
  })) {
    it(`preserves ${name} with independent raw/schema and both-client evidence`, async () => {
      const options = { prompt: [] };
      const warnings = [
        { type: "unsupported", feature: "native model ☃", details: "limit=42" },
        { type: "compatibility", feature: "" }, { type: "deprecated", setting: "", message: "use native setting" },
        { type: "other", message: "" }, { type: "other", message: "ordinary token-looking text sk-application" },
      ];
      const fetchWire = (streaming: boolean) => fetch(`${baseURL}/providerwire-v4/language-model`, { method: "POST", headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": name, "ai-language-model-streaming": String(streaming) }, body: JSON.stringify(options) });
      const raw = await (await fetchWire(false)).json();
      assert.equal(validateUnarySuccess(raw), true, JSON.stringify(validateUnarySuccess.errors));
      assert.deepEqual(raw.warnings, warnings); assert.deepEqual(raw.response, identity);
      assert.deepEqual(raw.content.map((part: any) => part.id), ["backend-secret", "backend-secret", "file-native", "backend-secret", ""]);
      assert.equal(raw.content[2].filename, "file-private"); assert.equal(raw.content[4].title, "");
      const ts = await model(name).doGenerate(options);
      const config = { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: name, options };
      const go = await captureGoClient(goClientBinary, { ...config, mode: "generate" });
      assert.equal(go.error, undefined);
      assert.deepEqual(ts.warnings, warnings); assert.deepEqual(go.result.warnings, warnings.map(w => Object.fromEntries(Object.entries(w).filter(([, value]) => value !== ""))));
      assert.deepEqual(ts.response?.body, raw); assert.deepEqual(go.result.response.body, raw);
      assert.equal(ts.response?.id, undefined); assert.equal(go.result.response.id, undefined);
      assert.equal(ts.response?.modelId, undefined); assert.equal(go.result.response.modelId, undefined);
      assert.equal(ts.response?.timestamp, undefined); assert.equal(go.result.response.timestamp, "0001-01-01T00:00:00Z");
      const rawFrames = (await (await fetchWire(true)).text()).split("\n\n").filter(Boolean).map(frame => JSON.parse(frame.slice("data: ".length)));
      for (const frame of rawFrames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
      assert.deepEqual(rawFrames[0], { type: "stream-start", warnings });
      assert.deepEqual(rawFrames.find(p => p.type === "response-metadata"), identity === undefined ? undefined : { type: "response-metadata", ...identity });
      assert.deepEqual(rawFrames.filter(p => p.type === "source"), raw.content);
      const tsParts = await collect((await model(name).doStream(options)).stream);
      assert.deepEqual(tsParts.map(part => part.type === "response-metadata" && part.timestamp ? { ...part, timestamp: part.timestamp.toISOString() } : part), rawFrames);
      const goStream = await captureGoClient(goClientBinary, { ...config, mode: "stream" });
      assert.equal(goStream.error, undefined);
      assert.deepEqual(tsParts[0], { type: "stream-start", warnings });
      assert.deepEqual(goStream.parts[0].warnings, go.result.warnings);
      const meta = tsParts.find(p => p.type === "response-metadata");
      assert.deepEqual(meta, identity === undefined ? undefined : { type: "response-metadata", ...identity, ...("timestamp" in identity ? { timestamp: new Date(identity.timestamp!) } : {}) });
      const goMeta = goStream.parts.find((p: any) => p.type === "response-metadata");
      assert.deepEqual(goMeta, identity === undefined ? undefined : { type: "response-metadata", ...identity });
      const sources = tsParts.filter(p => p.type === "source");
      assert.deepEqual(sources, raw.content);
      assert.deepEqual(goStream.parts.filter((p: any) => p.type === "source").map((p: any) => ({ ...p, id: p.id ?? "", title: p.title ?? "" })), sources.map((p: any) => ({ ...p, title: p.title ?? "" })));
    });
  }
});

describe("unary function tools through the authenticated real handler", () => {
  const tools = [{ type: "function" as const, name: "weather", inputSchema: { type: "object" as const }, strict: false }];
  const prompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "Weather in Rio?" }] }];

  it("completes two requests with one local execution in both clients", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    let executions = 0;
    const execute = (input: unknown) => { assert.deepEqual(input, { city: "Rio" }); executions++; return "sunny"; };
    const first = await gateway("unary-tools").doGenerate({ prompt, tools });
    const call = first.content.find(part => part.type === "tool-call");
    assert.ok(call && call.type === "tool-call");
    const value = execute(JSON.parse(call.input));
    const continuation = [...prompt,
      { role: "assistant" as const, content: [{ type: "tool-call" as const, toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input), providerOptions: call.providerMetadata }] },
      { role: "tool" as const, content: [{ type: "tool-result" as const, toolCallId: call.toolCallId, toolName: call.toolName, output: { type: "text" as const, value } }] }];
    const final = await gateway("unary-tools").doGenerate({ prompt: continuation, tools });
    assert.deepEqual(final.content, [{ type: "text", text: "It is sunny." }]);
    assert.equal(executions, 1);

    const config = { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "unary-tools", mode: "generate" };
    const goFirst = await captureGoClient(goClientBinary, { ...config, options: { prompt, tools } });
    assert.equal(goFirst.error, undefined);
    const goCall = goFirst.result.content.find((part: any) => part.type === "tool-call");
    assert.deepEqual(goCall, call);
    assert.deepEqual(goFirst.result.finishReason, first.finishReason);
    assert.deepEqual(goFirst.result.usage, first.usage);
    assert.equal(first.finishReason.unified, "tool-calls");
    const goValue = execute(JSON.parse(goCall.input));
    const goFinal = await captureGoClient(goClientBinary, { ...config, options: { prompt: [...prompt,
      { role: "assistant", content: [{ type: "tool-call", toolCallId: goCall.toolCallId, toolName: goCall.toolName, input: JSON.parse(goCall.input), providerOptions: goCall.providerMetadata }] },
      { role: "tool", content: [{ type: "tool-result", toolCallId: goCall.toolCallId, toolName: goCall.toolName, output: { type: "text", value: goValue } }] }], tools } });
    assert.equal(goFinal.error, undefined);
    assert.deepEqual(goFinal.result.content, final.content);
    assert.deepEqual(goFinal.result.finishReason, final.finishReason);
    assert.deepEqual(goFinal.result.usage, final.usage);
    assert.equal(final.finishReason.unified, "stop");
    assert.equal(executions, 2);
  });

  it("preserves enabled execution and dynamic markers in both clients", async () => {
    for (const modelID of ["unary-tools-provider-executed", "unary-tools-dynamic"]) {
      const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
      const ts = await gateway(modelID).doGenerate({ prompt, tools });
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID, mode: "generate", options: { prompt, tools } });
      assert.equal(go.error, undefined);
      const call = ts.content.find(part => part.type === "tool-call");
      assert.ok(call && call.type === "tool-call");
      assert.deepEqual(go.result.content.map((part: any) => part.type === "text" ? { ...part, text: part.text ?? "" } : part), ts.content);
      assert.equal(call.providerExecuted === true, modelID === "unary-tools-provider-executed");
      assert.equal(call.dynamic === true, modelID === "unary-tools-dynamic");
    }
  });
});

describe("streaming function tools through the authenticated real handler", () => {
  it("cancels between stateless steps without a second request in either client", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    const abort = new AbortController();
    let executions = 0;
    const before = await stats();
    const result = streamText({ model: gateway("stream-tools"), prompt: "Weather in Rio?", abortSignal: abort.signal, maxRetries: 0, stopWhen: stepCountIs(2), tools: {
      weather: tool({ inputSchema: jsonSchema<{city:string}>({ type: "object", properties: { city: { type: "string" } }, required: ["city"] }), execute: async input => { assert.equal(input.city, "Rio"); executions++; abort.abort(); return "sunny"; } }),
    } });
    let aborted = false;
    for await (const part of result.fullStream) if (part.type === "abort") aborted = true;
    assert.equal(aborted, true);
    assert.equal(executions, 1);
    assert.equal((await stats()).streamCalls - before.streamCalls, 1);
    const goBefore = await stats();
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "stream-tools", mode: "stream-loop", abortBetweenSteps: true });
    assert.deepEqual(go, { canceled: true, executions: 1 });
    assert.equal((await stats()).streamCalls - goBefore.streamCalls, 1);
  });

  it("transports basic tool results including selected empty scalars in both clients", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    const parts = await collect((await gateway("stream-tool-results").doStream({ prompt: [] })).stream);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "stream-tool-results", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    const tools = parts.filter(part => part.type === "tool-call" || part.type === "tool-result");
    assert.deepEqual(go.parts.filter((part: any) => part.type === "tool-call" || part.type === "tool-result"), tools);
    assert.deepEqual(tools.filter(part => part.type === "tool-result").map(part => part.result), [false, 0, "", [], {}]);
    assert.deepEqual(tools.map(part => part.toolCallId), ["a", "a", "b", "b", "c", "c", "d", "d", "e", "e"]);
    assert.equal(tools.at(-1)?.type, "tool-result");
    assert.equal((tools.at(-1) as any).isError, true);
  });

  it("preserves empty, malformed and escaped tool arguments through clean EOF for both clients", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    const parts = await collect((await gateway("stream-tool-arguments").doStream({ prompt: [] })).stream);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "stream-tool-arguments", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    const expectedInputs = ["", '{"service":', '"\\\n\t<>&\u2028\u2029'];
    const capturedGoParts = go.parts.map((part: any) => part.type === "tool-call" ? { ...part, input: part.input ?? "" } : part);
    for (const events of [parts, capturedGoParts] as LanguageModelV4StreamPart[][]) {
      assert.deepEqual(events.map(part => part.type), ["stream-start", ...expectedInputs.flatMap(() => ["tool-input-start", "tool-input-delta", "tool-input-end", "tool-call"]), "finish"]);
      assert.deepEqual(events.filter(part => part.type === "tool-input-delta").map(part => part.delta), expectedInputs);
      assert.deepEqual(events.filter(part => part.type === "tool-call").map(part => part.input), expectedInputs);
      assert.deepEqual(events.filter(part => part.type === "tool-call").map(part => part.toolCallId), ["a", "b", "c"]);
      const finish = events.at(-1);
      assert.ok(finish?.type === "finish");
      assert.equal(finish.finishReason.unified, "tool-calls");
    }
  });

  it("preserves exact provider input IDs, order, and empty deltas for both clients", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    const result = await gateway("stream-tools").doStream({ prompt: [] });
    const parts = await collect(result.stream);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "stream-tools", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    const normalize = (part: any) => part.type === "stream-start" ? { ...part, warnings: part.warnings ?? [] } : part;
    assert.deepEqual(go.parts.map(normalize), parts.map(normalize));
    assert.deepEqual(parts.map(part => part.type), ["stream-start", "tool-input-start", "tool-input-delta", "tool-input-delta", "tool-input-end", "tool-call", "finish"]);
    assert.deepEqual(parts[2], { type: "tool-input-delta", id: "call-weather", delta: "" });
  });

  it("runs stateless two-step Vercel and Go orchestration with one execution each", async () => {
    const gateway = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } });
    let executions = 0;
    const result = streamText({
      model: gateway("stream-tools"), prompt: "Weather in Rio?", maxRetries: 0, stopWhen: stepCountIs(2),
      tools: { weather: tool({ inputSchema: jsonSchema<{city:string}>({ type: "object", properties: { city: { type: "string" } }, required: ["city"] }), execute: async input => { assert.equal(input.city, "Rio"); executions++; return "sunny"; } }) },
    });
    for await (const part of result.fullStream) if (part.type === "error") throw part.error;
    assert.equal(await result.text, "It is sunny.");
    assert.equal((await result.steps).length, 2);
    assert.equal(executions, 1);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID: "stream-tools", mode: "stream-loop" });
    assert.equal(go.error, undefined);
    assert.deepEqual(go, { text: "It is sunny.", steps: 2, executions: 1 });
  });
});

describe("bounded provider raw usage through the real handler", () => {
  const native = { input_tokens: 32, cache_read_input_tokens: 18, service_tier: "standard", inference_geo: "us", nested: { tokens: [1, 2] } };
  for (const { id, raw } of [{ id: "raw-usage", raw: native }, { id: "raw-usage-empty", raw: {} }, { id: "success", raw: undefined }]) {
    it(`returns ${id} unary raw usage to both clients and validates the HTTP body`, async () => {
      const ts = await model(id).doGenerate({ prompt: [] });
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: id, mode: "generate", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.result.usage, ts.usage);
      assert.deepEqual(ts.usage.raw, raw);
      const http = await fetch(`${baseURL}/providerwire-v4/language-model`, {
        method: "POST",
        headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": id, "ai-language-model-streaming": "false" },
        body: JSON.stringify({ prompt: [] }),
      });
      assert.equal(http.status, 200);
      const body = await http.json();
      assert.equal(validateUnarySuccess(body), true, JSON.stringify(validateUnarySuccess.errors));
      assert.deepEqual(body.usage.raw, raw);
      assert.deepEqual(Object.keys(body).sort(), id === "success" ? ["content", "finishReason", "response", "usage", "warnings"] : ["content", "finishReason", "usage", "warnings"]);
    });

    it(`returns ${id} streaming finish raw usage to both clients and validates SSE frames`, async () => {
      const tsParts = await collect((await model(id).doStream({ prompt: [], includeRawChunks: false })).stream);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: id, mode: "stream", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      const tsFinish = tsParts.find(part => part.type === "finish");
      const goFinish = go.parts.find((part: { type: string }) => part.type === "finish") as { usage: { raw?: unknown } } | undefined;
      assert.ok(tsFinish?.type === "finish" && goFinish);
      assert.deepEqual(tsFinish.usage.raw, raw);
      assert.deepEqual(goFinish.usage, tsFinish.usage);
      const http = await fetch(`${baseURL}/providerwire-v4/language-model`, {
        method: "POST",
        headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": id, "ai-language-model-streaming": "true" },
        body: JSON.stringify({ prompt: [] }),
      });
      assert.equal(http.status, 200);
      const frames = (await http.text()).trim().split("\n\n").map(frame => JSON.parse(frame.slice("data: ".length))) as Array<{ usage?: { raw?: unknown } }>;
      assert.ok(frames.every(frame => validateStreamEvent(frame)));
      assert.deepEqual(frames.at(-1)?.usage?.raw, raw);
    });
  }
});

describe("explicit raw output through the real handler", () => {
  const projectedEcho = { type: "response.created", response: { id: "resp_1", tools: [{ type: "mcp", server_label: "docs", headers: null, server_url: "https://mcp.example/mcp?region=eu" }] } };

  for (const includeRawChunks of [undefined, false, true]) {
    it(`streams raw parts to both clients only when requested (includeRawChunks: ${includeRawChunks})`, async () => {
      const options: LanguageModelV4CallOptions = { prompt: [], ...(includeRawChunks === undefined ? {} : { includeRawChunks }) };
      const ts = await collect((await model("raw").doStream(options)).stream);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: "raw", mode: "stream", options });
      assert.equal(go.error, undefined);
      const expectedTypes = includeRawChunks
        ? ["stream-start", "raw", "text-start", "raw", "text-delta", "raw", "text-end", "finish"]
        : ["stream-start", "text-start", "text-delta", "text-end", "finish"];
      assert.deepEqual(ts.map(part => part.type), expectedTypes);
      assert.deepEqual(go.parts.map((part: { type: string }) => part.type), expectedTypes);
      const tsRaw = ts.flatMap(part => part.type === "raw" ? [part.rawValue] : []);
      const goRaw = go.parts.flatMap((part: { type: string; rawValue?: unknown }) => part.type === "raw" ? [part.rawValue] : []);
      assert.deepEqual(tsRaw, includeRawChunks ? [projectedEcho, undefined, { type: "message_stop" }] : []);
      assert.deepEqual(goRaw, tsRaw);

      const http = await fetch(`${baseURL}/providerwire-v4/language-model`, {
        method: "POST",
        headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": "raw", "ai-language-model-streaming": "true" },
        body: JSON.stringify(options),
      });
      assert.equal(http.status, 200);
      const text = await http.text();
      assert.doesNotMatch(text, /private-/);
      const frames = text.trim().split("\n\n").map(frame => JSON.parse(frame.slice("data: ".length)));
      for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
      assert.equal(frames.filter(frame => frame.type === "raw").length, includeRawChunks ? 3 : 0);
      if (includeRawChunks) assert.deepEqual(frames.filter(frame => frame.type === "raw")[1], { type: "raw" });
    });
  }

  it("accepts the flag on unary calls in both clients without raw output", async () => {
    const ts = await model("raw").doGenerate({ prompt: [], includeRawChunks: true });
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: "raw", mode: "generate", options: { prompt: [], includeRawChunks: true } });
    assert.equal(go.error, undefined);
    assert.deepEqual(ts.content, [{ type: "text", text: "hello" }]);
    assert.deepEqual(go.result.content, ts.content);
  });
});

describe("authentic metadata replay with unchanged direct expectations", () => {
  for (const fixture of [
    { id: "simple-text", family: "anthropic", path: "anthropic/recorded/simple-text" },
    { id: "tool-call", family: "anthropic", path: "anthropic/recorded/tool-call" },
    { id: "thinking-tool-signature-roundtrip", family: "anthropic", path: "anthropic/recorded/thinking-tool-signature-roundtrip" },
    { id: "openai-reasoning-text", family: "openai", path: "openai/recorded/reasoning-text" },
    { id: "anthropic-programmatic-tool-calling", family: "anthropic", path: "anthropic/upstream/programmatic-tool-calling" },
    { id: "anthropic-tool-search-bm25", family: "anthropic", path: "anthropic/upstream/tool-search-bm25" },
    { id: "anthropic-tool-search-regex", family: "anthropic", path: "anthropic/upstream/tool-search-regex" },
    { id: "anthropic-tool-search-deferred-bm25", family: "anthropic", path: "anthropic/upstream/tool-search-deferred-bm25" },
    { id: "anthropic-tool-search-deferred-regex", family: "anthropic", path: "anthropic/upstream/tool-search-deferred-regex" },
    { id: "openai-reasoning-encrypted-content", family: "openai", path: "openai/upstream/reasoning-encrypted-content" },
    { id: "openai-shell", family: "openai", path: "openai/upstream/shell" },
  ]) {
    it(`replays ${fixture.path} through both clients without rewriting inputs or expectations`, async () => {
      const dir = resolve(TEST_DIR, `../../../test/conformance/${fixture.path}`);
      const cfg = loadConfig(dir);
      const prompt = cfg.prompt ?? CONFORMANCE_DEFAULT_PROMPT;
      const lines = (name: string) => readFileSync(join(dir, name), "utf8").trim().split("\n").map(line => JSON.parse(line));
      const expectedChunks = lines("expected.jsonl");
      const expectedRequests = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
      const captured = async () => await (await fetch(`${baseURL}/recorded-usage/${fixture.id}/requests`)).json() as { count: number; requests: Array<{ method: string; url: string; headers: Record<string, string[]>; body: string }> };
      const before = (await captured()).count;
      const result = streamText({ model: createGateway({ apiKey: "runtime-test-key", baseURL: `${baseURL}/recorded-usage` })(fixture.id), prompt, ...(cfg.system ? { instructions: cfg.system } : {}), tools: buildTools(cfg.tools, cfg.providerTools), providerOptions: cfg.providerOptions as LanguageModelV4CallOptions["providerOptions"], stopWhen: stepCountIs(cfg.stopWhenStepCount ?? 1), maxRetries: 0, _internal: { generateId: mockId("id") } });
      const actualChunks = [];
      for await (const chunk of result.toUIMessageStream()) actualChunks.push(JSON.parse(JSON.stringify(chunk)));
      assert.deepEqual(actualChunks, expectedChunks);
      const definitions = Object.entries(cfg.tools ?? {}).map(([name, definition]) => ({ type: "function", name, description: definition.description, inputSchema: definition.inputSchema, ...(definition.strict != null ? { strict: definition.strict } : {}), ...(definition.providerOptions ? { providerOptions: definition.providerOptions } : {}) }));
      const providerDefinitions = Object.entries(cfg.providerTools ?? {}).map(([name, definition]) => ({ type: "provider", name, id: definition.id, ...(definition.args ? { args: definition.args } : {}) }));
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/recorded-usage`, accessToken: "runtime-test-key", modelID: fixture.id, mode: "recorded-ui", instructions: cfg.system ?? "", steps: cfg.stopWhenStepCount ?? 1, toolResults: Object.fromEntries(Object.entries(cfg.tools ?? {}).map(([name, definition]) => [name, (definition.mockResults ?? []).map(orderFixtureMockResult)])), options: { prompt: [{ role: "user", content: [{ type: "text", text: prompt }] }], providerOptions: cfg.providerOptions, tools: [...definitions, ...providerDefinitions] } });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.chunks, expectedChunks);
      const requests = (await captured()).requests.slice(before);
      assert.equal(requests.length, expectedRequests.length * 2);
      const normalized = requests.map(request => normalizeRequestSnapshot(fixture.family, request, request.body));
      const project = (snapshot: (typeof normalized)[number]) => requestSnapshotForComparison(fixture.family, snapshot);
      for (const [client, snapshots] of [
        ["typescript", normalized.slice(0, expectedRequests.length)],
        ["go", normalized.slice(expectedRequests.length)],
      ] as const) {
        assert.deepEqual(snapshots.map(project), expectedRequests.map(project), `${client} native request snapshots`);
      }
    });
  }
});

describe("unchanged Bedrock preamble fixtures through the real handler", () => {
  const fixtures = [
    { id: "bedrock-json-tool-with-preamble", path: "bedrock/upstream/json-tool-with-preamble" },
    { id: "bedrock-json-tool-with-multiple-preamble-blocks", path: "bedrock/upstream/json-tool-with-multiple-preamble-blocks" },
    { id: "bedrock-json-with-tool", path: "bedrock/upstream/json-with-tool" },
    { id: "bedrock-json-with-tools", path: "bedrock/upstream/json-with-tools" },
  ];
  for (const fixture of fixtures) {
    it(`delivers ${fixture.path} provider parts unchanged to both clients`, async () => {
      const dir = resolve(TEST_DIR, `../../../test/conformance/${fixture.path}`);
      const cfg = loadConfig(dir);
      const expectedParts = (JSON.parse(readFileSync(join(dir, "expected-provider-parts.jsonl"), "utf8")) as { parts: unknown[] }).parts;
      const expectedRequests = parseRequestSnapshots(readFileSync(join(dir, "expected-requests.jsonl"), "utf8"));
      const captured = async () => await (await fetch(`${baseURL}/recorded-usage/${fixture.id}/requests`)).json() as { count: number; requests: Array<{ method: string; url: string; headers: Record<string, string[]>; body: string }> };
      const before = (await captured()).count;
      const tools = Object.entries(cfg.tools ?? {}).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([name, definition]) => ({ type: "function" as const, name, description: definition.description, inputSchema: definition.inputSchema }));
      const options = {
        prompt: [{ role: "user" as const, content: [{ type: "text" as const, text: cfg.prompt ?? CONFORMANCE_DEFAULT_PROMPT }] }],
        includeRawChunks: true,
        responseFormat: { type: "json" as const, schema: cfg.responseFormat?.schema },
        ...(tools.length > 0 ? { tools } : {}),
      };
      const ts = await collect((await createGateway({ apiKey: "runtime-test-key", baseURL: `${baseURL}/recorded-usage` })(fixture.id).doStream(options as LanguageModelV4CallOptions)).stream);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/recorded-usage`, accessToken: "runtime-test-key", modelID: fixture.id, mode: "stream", options });
      assert.equal(go.error, undefined);
      assert.deepEqual(JSON.parse(JSON.stringify(ts)), expectedParts);
      assert.deepEqual(go.parts, expectedParts);
      const requests = (await captured()).requests.slice(before);
      assert.equal(requests.length, expectedRequests.length * 2);
      const normalized = requests.map(request => normalizeRequestSnapshot("bedrock", request, request.body));
      for (const snapshots of [normalized.slice(0, expectedRequests.length), normalized.slice(expectedRequests.length)]) {
        assert.deepEqual(snapshots.map(snapshot => requestSnapshotForComparison("bedrock", snapshot)), expectedRequests.map(snapshot => requestSnapshotForComparison("bedrock", snapshot)));
      }
    });

    it(`assembles ${fixture.path} UI chunks identically to the direct provider through the TypeScript client`, async () => {
      const dir = resolve(TEST_DIR, `../../../test/conformance/${fixture.path}`);
      const cfg = loadConfig(dir);
      const expectedChunks = readFileSync(join(dir, "expected.jsonl"), "utf8").trim().split("\n").map(line => JSON.parse(line));
      const output = buildOutput(cfg) as Parameters<typeof streamText>[0]["output"];
      const result = streamText(buildStreamTextOptions(cfg, {
        model: createGateway({ apiKey: "runtime-test-key", baseURL: `${baseURL}/recorded-usage` })(fixture.id),
        messages: buildMessages(cfg, cfg.prompt ?? CONFORMANCE_DEFAULT_PROMPT),
        prompt: cfg.prompt ?? CONFORMANCE_DEFAULT_PROMPT,
        tools: buildTools(cfg.tools, cfg.providerTools),
        output,
        stopWhen: stepCountIs(cfg.stopWhenStepCount ?? 1),
        generateId: mockId("id"),
      }) as Parameters<typeof streamText>[0]);
      if (output) Promise.resolve(result.output).catch(() => undefined);
      const actualChunks = [];
      for await (const chunk of result.toUIMessageStream(cfg.streamOptions ?? {})) actualChunks.push(JSON.parse(JSON.stringify(chunk)));
      assert.deepEqual(actualChunks, expectedChunks);
    });
  }
});

describe("synthetic retired text block through the real handler", () => {
  it("rejects a delta for a retired block in the SSE stream and both Gateway clients", async () => {
    const modelID = "stream-superseded-text-late-delta";
    const response = await fetch(`${baseURL}/providerwire-v4/language-model`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "ai-language-model-specification-version": "4",
        "ai-language-model-id": modelID,
        "ai-language-model-streaming": "true",
      },
      body: JSON.stringify({ prompt: [] }),
    });
    assert.equal(response.status, 200);
    const frames = (await response.text()).trimEnd().split("\n\n").map(frame => JSON.parse(frame.slice("data: ".length)));
    for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
    assert.deepEqual(frames.slice(0, -1), [
      { type: "stream-start", warnings: [] },
      { type: "text-start", id: "0" },
      { type: "text-delta", id: "0", delta: "Preamble" },
      { type: "text-start", id: "1" },
    ]);
    assert.equal(frames.at(-1).type, "error");
    assert.equal(frames.at(-1).error.code, "internal_error");

    const tsParts = await collect((await model(modelID).doStream({ prompt: [] })).stream);
    const go = await captureGoClient(goClientBinary, {
      baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID, mode: "stream", options: { prompt: [] },
    });
    assert.equal(go.error, undefined);
    for (const parts of [tsParts.map(part => JSON.parse(JSON.stringify(part))), go.parts]) {
      assert.deepEqual(parts.map((part: { type: string }) => part.type), ["stream-start", "text-start", "text-delta", "text-start", "error"]);
      assert.equal(parts.some((part: { type: string }) => part.type === "finish" || part.type === "text-end"), false);
      assert.equal(parts.at(-1).error.message, "internal error");
      assert.equal(parts.at(-1).error.statusCode, 500);
    }
  });
});

describe("synthetic interrupted stream through the real handler", () => {
  const modelID = "stream-interrupted";

  it("preserves partial blocks and the interrupted finish in SSE and both Gateway clients", async () => {
    const response = await fetch(`${baseURL}/providerwire-v4/language-model`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "ai-language-model-specification-version": "4",
        "ai-language-model-id": modelID,
        "ai-language-model-streaming": "true",
      },
      body: JSON.stringify({ prompt: [] }),
    });
    assert.equal(response.status, 200);
    const frames = (await response.text()).trimEnd().split("\n\n").map(frame => {
      assert.ok(frame.startsWith("data: "));
      return JSON.parse(frame.slice("data: ".length));
    });
    for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
    assert.deepEqual(frames, [
      { type: "stream-start", warnings: [] },
      { type: "text-start", id: "text" },
      { type: "text-delta", id: "text", delta: "Partial answer" },
      { type: "reasoning-start", id: "reasoning" },
      { type: "reasoning-delta", id: "reasoning", delta: "Thinking" },
      { type: "tool-input-start", id: "call", toolName: "lookup" },
      { type: "tool-input-delta", id: "call", delta: "{" },
      { type: "finish", finishReason: { unified: "interrupted" }, usage: { inputTokens: {}, outputTokens: {} } },
    ]);

    const tsParts = await collect((await model(modelID).doStream({ prompt: [] })).stream);
    const go = await captureGoClient(goClientBinary, {
      baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID, mode: "stream", options: { prompt: [] },
    });
    assert.equal(go.error, undefined);
    assert.deepEqual(tsParts, frames);
    assert.deepEqual(go.parts, frames);
  });

  it("retains the partial answer and interrupted UI finish in both SDKs", async () => {
    const result = streamText({ model: model(modelID), prompt: "test", maxRetries: 0, _internal: { generateId: mockId("id") } });
    const tsChunks = [];
    for await (const parsed of parseJsonEventStream({ stream: result.toUIMessageStreamResponse().body!, schema: uiMessageChunkSchema })) {
      if (!parsed.success) throw parsed.error;
      tsChunks.push(parsed.value);
    }
    assert.equal(await result.text, "Partial answer");
    assert.equal(await result.finishReason, "interrupted");

    const go = await captureGoClient(goClientBinary, {
      baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID, mode: "recorded-ui", steps: 1,
      options: { prompt: [{ role: "user", content: [{ type: "text", text: "test" }] }] },
    });
    assert.equal(go.error, undefined);
    for (const chunk of go.chunks) assert.equal((await safeValidateTypes({ value: chunk, schema: uiMessageChunkSchema })).success, true, JSON.stringify(chunk));
    for (const chunks of [tsChunks, go.chunks]) {
      assert.deepEqual(chunks.filter((chunk: { type: string }) => chunk.type === "text-delta"), [
        { type: "text-delta", id: "text", delta: "Partial answer" },
      ]);
      assert.deepEqual(chunks.at(-1), { type: "finish", finishReason: "interrupted" });
      assert.equal(chunks.some((chunk: { type: string }) => chunk.type === "error"), false);
      let assembled: UIMessage | undefined;
      for await (const message of readUIMessageStream({ stream: simulateReadableStream({ chunks }), terminateOnError: true })) {
        assembled = message;
      }
      assert.ok(assembled);
      const text = assembled.parts.filter(part => part.type === "text").map(part => part.text);
      const reasoning = assembled.parts.filter(part => part.type === "reasoning").map(part => part.text);
      const tools = assembled.parts.filter(isToolUIPart);
      assert.deepEqual(text, ["Partial answer"]);
      assert.deepEqual(reasoning, ["Thinking"]);
      assert.deepEqual(tools.map(({ toolCallId, state }) => ({ toolCallId, state })), [{ toolCallId: "call", state: "input-streaming" }]);
    }
  });
});

describe("sequential response segments through the real handler", () => {
  for (const shape of ["anthropic", "openai"] as const) {
    it(`delivers every ${shape}-shaped segment to both clients`, async () => {
      const modelID = `sequential-segments-${shape}`;
      const response = await fetch(`${baseURL}/providerwire-v4/language-model`, { method: "POST", headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": modelID, "ai-language-model-streaming": "true" }, body: JSON.stringify({ prompt: [] }) });
      const frames = (await response.text()).split("\n\n").filter(Boolean).map((frame) => JSON.parse(frame.slice("data: ".length)));
      for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
      const finishes = shape === "anthropic" ? 2 : 1;
      assert.equal(frames.filter((frame) => frame.type === "response-metadata").length, 2);
      assert.equal(frames.filter((frame) => frame.type === "finish").length, finishes);
      assert.equal(frames.some((frame) => frame.type === "error"), false);
      assert.equal(frames.at(-1).type, "finish");

      const ts = await collect((await model(modelID).doStream({ prompt: [] })).stream);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID, mode: "stream", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      const lastUsage = (parts: any[]) => parts.filter((part) => part.type === "finish").at(-1).usage;
      assert.deepEqual(lastUsage(ts).inputTokens.total, 5);
      assert.deepEqual(lastUsage(ts).outputTokens.total, 6);
      assert.deepEqual(lastUsage(go.parts).inputTokens.total, 5);
      assert.deepEqual(lastUsage(go.parts).outputTokens.total, 6);
      assert.deepEqual(ts.filter((part) => part.type === "finish").length, finishes);
      assert.deepEqual(go.parts.filter((part: { type: string }) => part.type === "finish").length, finishes);

      const result = streamText({ model: model(modelID), prompt: "test", maxRetries: 0, _internal: { generateId: mockId("id") } });
      const tsChunks = [];
      for await (const parsed of parseJsonEventStream({ stream: result.toUIMessageStreamResponse().body!, schema: uiMessageChunkSchema })) {
        assert.equal(parsed.success, true);
        if (parsed.success) tsChunks.push(JSON.parse(JSON.stringify(parsed.value)));
      }
      const goUI = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID, mode: "recorded-ui", steps: 1, options: { prompt: [{ role: "user", content: [{ type: "text", text: "test" }] }] } });
      assert.equal(goUI.error, undefined);
      for (const chunk of goUI.chunks) assert.equal((await safeValidateTypes({ value: chunk, schema: uiMessageChunkSchema })).success, true, JSON.stringify(chunk));
      assert.deepEqual(goUI.chunks, tsChunks);
      const deltas = tsChunks.filter((chunk: any) => chunk.type === "text-delta").map((chunk: any) => chunk.delta);
      assert.deepEqual(deltas, ["first ", "second"]);
      if (shape === "anthropic") {
        const textIDs = (parts: any[]) => parts.filter((part) => part.type === "text-start").map((part) => part.id);
        assert.deepEqual(textIDs(ts), ["0", "0"]);
        assert.deepEqual(textIDs(go.parts), ["0", "0"]);
      }
    });
  }
});

describe("unchanged recorded Anthropic usage through the real Gateway streaming handler", () => {
  for (const name of ["usage-compaction-advisor", "usage-fallback"]) {
    it(`preserves ${name} per-step usage for both clients`, async () => {
      const dir = resolve(TEST_DIR, `../../../test/conformance/anthropic/recorded/${name}`);
      const config = readFileSync(join(dir, "config.yaml"), "utf8");
      const prompt = config.match(/^prompt: (.+)$/m)?.[1];
      assert.ok(prompt);
      const originalPrompt = JSON.parse(prompt) as string;
      const expected = JSON.parse(readFileSync(join(dir, "expected-usage.json"), "utf8")) as unknown[];
      const readCount = async () => (await (await fetch(`${baseURL}/recorded-usage/${name}/requests`)).json() as { count: number }).count;
      const countBefore = await readCount();
      const result = streamText({ model: createGateway({ apiKey: "runtime-test-key", baseURL: `${baseURL}/recorded-usage` })(name), prompt: originalPrompt, maxRetries: 0 });
      for await (const part of result.fullStream) if (part.type === "error") throw part.error;
      assert.deepEqual((await result.steps).map(step => ({
        inputTokens: {
          total: step.usage.inputTokens,
          noCache: step.usage.inputTokenDetails.noCacheTokens,
          cacheRead: step.usage.inputTokenDetails.cacheReadTokens,
          cacheWrite: step.usage.inputTokenDetails.cacheWriteTokens,
        },
        outputTokens: { total: step.usage.outputTokens },
        raw: step.usage.raw,
      })), expected);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/recorded-usage`, accessToken: "runtime-test-key", modelID: name, mode: "stream", options: { prompt: [{ role: "user", content: [{ type: "text", text: originalPrompt }] }] } });
      assert.equal(go.error, undefined);
      assert.deepEqual(go.parts.filter((part: { type: string }) => part.type === "finish").map((part: { usage: unknown }) => part.usage), expected);
      assert.equal(await readCount(), countBefore + 2);
    });
  }
});

describe("provider-executed tools through the real handler", () => {
  for (const streaming of [false, true]) for (const isError of [false, true]) for (const mcp of [false, true]) {
    it(`${streaming ? "stream" : "unary"} deferred ${isError ? "error" : "success"} ${mcp ? "MCP" : "provider"} result completes with both clients`, async () => {
      const modelID = isError ? "hosted-deferred-error" : "hosted-deferred";
      const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/providerwire-v4` })(modelID);
      const settings = { tools: [{ type: "provider" as const, id: "anthropic.code_execution_20260120" as const, name: "code", args: {} }], providerOptions: { anthropic: { disableParallelToolUse: false, ...(mcp ? { mcpServers: [{ type: "url", name: "echo", url: "https://mcp.example.test", authorizationToken: "dummy" }] } : {}) } } };
      const expectedMetadata = { anthropic: mcp ? { type: "mcp-tool-use", serverName: "echo", private: "hidden" } : { caller: { type: "direct" }, private: "hidden" } };
      const firstPrompt = [{ role: "user" as const, content: [{ type: "text" as const, text: "hello" }] }];
      const before = await stats();
      for (const transport of ["vercel", "go"] as const) {
        const request = async (history: LanguageModelV4CallOptions["prompt"]) => {
          const options = { ...settings, prompt: history };
          if (transport === "vercel") {
            if (streaming) return await collect((await client.doStream(options)).stream);
            return (await client.doGenerate(options)).content;
          }
          const result = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "token", modelID, mode: streaming ? "stream" : "generate", options });
          assert.equal(result.error, undefined);
          return streaming ? result.parts : result.result.content;
        };
        const first = await request(firstPrompt);
        const call = first.find((part: any) => part.type === "tool-call");
        assert.ok(call);
        assert.equal(call.providerExecuted, true);
        assert.equal(call.dynamic, true);
        assert.deepEqual(call.providerMetadata, expectedMetadata);
        assert.equal(first.filter((part: any) => part.type === "tool-result").length, 0);
        const historyCall = { type: "tool-call" as const, toolCallId: call.toolCallId, toolName: call.toolName, input: JSON.parse(call.input), providerExecuted: true, providerOptions: call.providerMetadata };
        const second = await request([...firstPrompt, { role: "assistant", content: [historyCall] }]);
        const result = second.find((part: any) => part.type === "tool-result");
        assert.ok(result);
        assert.equal(result.isError ?? false, isError);
        assert.deepEqual(result.result, { result: "done" });
        assert.deepEqual(result.providerMetadata, expectedMetadata);
        assert.equal(second.filter((part: any) => part.type === "tool-call").length, 0);
        const historyResult = { type: "tool-result" as const, toolCallId: result.toolCallId, toolName: result.toolName, output: { type: (isError ? "error-json" : "json") as "error-json" | "json", value: result.result }, providerOptions: result.providerMetadata };
        const final = await request([...firstPrompt, { role: "assistant", content: [historyCall, historyResult] }]);
        assert.equal(final.filter((part: any) => part.type === "text" || part.type === "text-delta").map((part: any) => part.text ?? part.delta).join(""), "finished");
        for (const parts of [first, second, final]) {
          assert.ok(!JSON.stringify(parts).includes("private-token"));
          if (parts !== final) assert.ok(JSON.stringify(parts).includes("hidden"));
        }
      }
      const after = await stats();
      assert.equal(after.successCalls - before.successCalls, 6);
      assert.equal(after.streamCalls - before.streamCalls, streaming ? 6 : 0);
    });
  }
});

describe("real ProviderWire V4 streaming runtime", () => {
  it("consumes normalized text, metadata, warnings, finish, and clean EOF", async () => {
    const result = await model("success").doStream({ prompt: [] });
    const parts = await collect(result.stream);

    assert.deepEqual(parts.map((part) => part.type), [
      "stream-start",
      "response-metadata",
      "text-start",
      "text-delta",
      "text-delta",
      "text-end",
      "finish",
    ]);
    assert.deepEqual(parts[0], {
      type: "stream-start",
      warnings: [{ type: "other", message: "private warning" }],
    });
    assert.deepEqual(parts.filter((part) => part.type === "text-delta").map((part) => part.delta), [
      "",
      "hello from Go stream",
    ]);
    const metadata = parts.find((part) => part.type === "response-metadata");
    assert.equal(metadata?.type, "response-metadata");
    if (metadata?.type === "response-metadata") {
      assert.equal(metadata.id, "stream-response-1");
      assert.equal(metadata.modelId, "private-backend");
      assert.equal(metadata.timestamp instanceof Date, true);
    }
  });

  it("delivers compact execution and event-local summaries through both clients and consumer middleware", async () => {
    const parts = await collect((await model("execution-errors").doStream({ prompt: [] })).stream);
    assert.deepEqual(parts.map(part => part.type), ["stream-start", "error", "text-start", "error", "text-delta", "text-end", "finish"]);
    for (const part of parts) assert.ok(validateStreamEvent(part), JSON.stringify(validateStreamEvent.errors));
    const current = parts.filter(part => part.type === "error").map(part => (part.error as any).data);
    assert.deepEqual(current.map(data => data.nativeError.statusCode), [503, 401]);
    const finish = parts.at(-1) as any;
    assert.deepEqual(finish.providerMetadata.gateway.execution.attempts, [{ provider: "test", providerInstance: "configured", modelId: "errors", outcome: "selected" }]);
    assert.equal(JSON.stringify(finish).includes("nativeError"), false);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "test", modelID: "execution-errors", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    assert.deepEqual(go.parts.filter((part: any) => part.type === "error").map((part: any) => part.error.data), current);
    const middlewareErrors: unknown[] = [];
    const wrapped = wrapLanguageModel({ model: model("execution-errors"), middleware: { specificationVersion: "v4", wrapStream: async ({ doStream }) => {
      const result = await doStream();
      return { ...result, stream: result.stream.pipeThrough(new TransformStream({ transform(part, controller) {
        if (part.type === "error") middlewareErrors.push((part.error as any).data);
        controller.enqueue(part);
      } })) };
    } } });
    const high = streamText({ model: wrapped, prompt: "hi", maxRetries: 0, onError() {} });
    const normalized: unknown[] = [];
    for await (const part of high.fullStream) if (part.type === "error") normalized.push((part.error as any).data.data);
    assert.deepEqual(normalized, current);
    assert.deepEqual(middlewareErrors, current);
    assert.equal(await high.text, "after errors");
    assert.deepEqual(await high.providerMetadata, finish.providerMetadata);
    const observed = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "test", modelID: "execution-errors", mode: "execution-observe", options: { prompt: [] } });
    assert.equal(observed.error, undefined);
    assert.deepEqual(observed.observed, current);
    assert.deepEqual(observed.normalized, current);
    assert.equal(observed.text, "after errors");
    assert.deepEqual(observed.metadata, finish.providerMetadata);
  });

  it("delivers native summaries without configured attribution through both clients", async () => {
    const parts = await collect((await model("unconfigured-errors").doStream({ prompt: [] })).stream);
    for (const part of parts) assert.ok(validateStreamEvent(part), JSON.stringify(validateStreamEvent.errors));
    assert.deepEqual(parts.map(part => part.type), ["stream-start", "error", "text-start", "error", "text-delta", "text-end", "finish"]);
    const data = parts.filter(part => part.type === "error").map(part => (part.error as any).data);
    assert.deepEqual(data, [
      { nativeError: { message: "private overload", statusCode: 503 } },
      { nativeError: { message: "private dependency", statusCode: 401 } },
    ]);
    assert.equal((parts.at(-1) as any).providerMetadata, undefined);
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "test", modelID: "unconfigured-errors", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    assert.deepEqual(go.parts.filter((part: any) => part.type === "error").map((part: any) => part.error.data), data);
    assert.equal(JSON.stringify(go.parts).includes('"execution"'), false);
  });

  it("redacts configured keys only in Gateway summaries through both clients", async () => {
    const parts = await collect((await model("unconfigured-key-errors").doStream({ prompt: [] })).stream);
    for (const part of parts) assert.ok(validateStreamEvent(part), JSON.stringify(validateStreamEvent.errors));
    assert.deepEqual(parts.map(part => part.type), ["stream-start", "error", "text-start", "text-delta", "text-end", "finish"]);
    const data = (parts.find(part => part.type === "error") as any).error.data;
    assert.deepEqual(data, { nativeError: { message: "[REDACTED] own-byok-key", type: "[REDACTED]", code: "[REDACTED]", statusCode: 503 } });
    assert.equal((parts.find(part => part.type === "text-delta") as any).delta, "configured-test-key");
    assert.deepEqual((parts.at(-1) as any).providerMetadata, { native: { opaque: "configured-test-key" } });
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "test", modelID: "unconfigured-key-errors", mode: "stream", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    assert.deepEqual(go.parts.find((part: any) => part.type === "error").error.data, data);
    assert.deepEqual(go.parts.at(-1).providerMetadata, (parts.at(-1) as any).providerMetadata);
    assert.equal(JSON.stringify(go.parts).includes('"execution"'), false);
  });

  it("preserves ordered provider errors and emits terminal timeout", async () => {
    const withErrors = await model("stream-errors").doStream({ prompt: [] });
    const errorParts = await collect(withErrors.stream);
    assert.deepEqual(errorParts.map((part) => part.type), [
      "stream-start",
      "error",
      "text-start",
      "error",
      "text-delta",
      "text-end",
      "finish",
    ]);
    assert.deepEqual(
      errorParts
        .filter((part) => part.type === "error")
        .map((part) => (part.error as { code: string }).code),
      ["overloaded", "failed_dependency"],
    );

    const timedOut = await model("stream-timeout").doStream({ prompt: [] });
    const timeoutParts = await collect(timedOut.stream);
    assert.deepEqual(timeoutParts.map((part) => part.type), ["stream-start", "error"]);
    const timeout = timeoutParts[1];
    assert.equal(timeout.type, "error");
    if (timeout.type === "error") {
      assert.equal((timeout.error as { code: string }).code, "timeout");
    }
  });

  for (const includeRawChunks of [false, true]) {
    it(`carries status-less provider errors and value-less raw parts and ends after a final error (includeRawChunks: ${includeRawChunks})`, async () => {
      const options: LanguageModelV4CallOptions = { prompt: [], ...(includeRawChunks ? { includeRawChunks } : {}) };
      const ts = await collect((await model("stream-status-less").doStream(options)).stream);
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "runtime-test-key", modelID: "stream-status-less", mode: "stream", options });
      assert.equal(go.error, undefined);
      const expectedTypes = includeRawChunks
        ? ["stream-start", "raw", "error", "text-start", "text-delta", "text-end", "raw", "error"]
        : ["stream-start", "error", "text-start", "text-delta", "text-end", "error"];
      assert.deepEqual(ts.map(part => part.type), expectedTypes);
      assert.deepEqual(go.parts.map((part: { type: string }) => part.type), expectedTypes);
      for (const part of ts.filter(part => part.type === "raw")) assert.deepEqual(part, { type: "raw" });
      for (const part of go.parts.filter((part: { type: string }) => part.type === "raw")) assert.deepEqual(part, { type: "raw" });

      const tsErrors = ts.flatMap(part => part.type === "error" ? [part.error as Record<string, unknown>] : []);
      const goErrors = go.parts.flatMap((part: { type: string; error?: Record<string, unknown> }) => part.type === "error" ? [part.error!] : []);
      assert.equal(tsErrors.length, 2);
      assert.equal(goErrors.length, 2);
      for (const [index, { data, ...base }] of tsErrors.entries()) {
        assert.deepEqual(base, { message: "provider stream error", type: "internal_server_error", param: null, code: "provider_error", retryable: false });
        const { data: goData, ...goBase } = goErrors[index]!;
        assert.equal(goBase.message, "provider stream error");
        assert.equal(goBase.statusCode || undefined, undefined);
        assert.equal(goBase.isRetryable, false);
        assert.doesNotMatch(JSON.stringify(goBase), /private/);
        assert.deepEqual(goData, data);
        assert.deepEqual(data, { nativeError: { message: "private native stream failure" } });
      }

      const http = await fetch(`${baseURL}/providerwire-v4/language-model`, {
        method: "POST",
        headers: { "content-type": "application/json", "ai-language-model-specification-version": "4", "ai-language-model-id": "stream-status-less", "ai-language-model-streaming": "true" },
        body: JSON.stringify(options),
      });
      assert.equal(http.status, 200);
      const frames = (await http.text()).trim().split("\n\n").map(frame => JSON.parse(frame.slice("data: ".length)));
      for (const frame of frames) assert.equal(validateStreamEvent(frame), true, JSON.stringify(validateStreamEvent.errors));
      assert.deepEqual(frames.map(frame => frame.type), expectedTypes);
      assert.equal(frames.some(frame => frame.type === "error" && frame.error.code !== "provider_error"), false);
      assert.equal(frames.some(frame => frame.type === "error" && "statusCode" in frame.error), false);
    });
  }

  it("propagates abort after stream establishment", async () => {
    const initial = await stats();
    const controller = new AbortController();
    const result = await model("stream-blocking").doStream({ prompt: [], abortSignal: controller.signal });
    await waitFor(
      async () => (await stats()).streamBlockingCalls > initial.streamBlockingCalls ? true : undefined,
      2_000,
    );

    controller.abort();
    await assert.rejects(async () => await collect(result.stream));
    await waitFor(async () => (await stats()).cancellations > initial.cancellations ? true : undefined, 2_000);
  });
});

describe("real ProviderWire V4 unary runtime", () => {
  it("retains failed attempts and selected metadata through both generation APIs and middleware", async () => {
    const before = await stats();
    const observed: unknown[] = [];
    const wrapped = wrapLanguageModel({ model: model("execution-fallback"), middleware: { specificationVersion: "v4", wrapGenerate: async ({ doGenerate }) => {
      const result = await doGenerate();
      observed.push(result.providerMetadata);
      return result;
    } } });
    const ts = await generateText({ model: wrapped, prompt: "hi", maxRetries: 0 });
    const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "token", modelID: "execution-fallback", mode: "execution-generate", options: { prompt: [] } });
    assert.equal(go.error, undefined);
    const metadata = ts.providerMetadata as any;
    assert.deepEqual(go.metadata.gateway.execution, metadata.gateway.execution);
    assert.deepEqual(observed, [ts.providerMetadata]);
    assert.deepEqual(metadata.gateway.execution.attempts.map((attempt: any) => attempt.outcome), ["failed", "selected"]);
    assert.equal(metadata.gateway.execution.attempts[0].error.statusCode, 503);
    const after = await stats();
    assert.equal(after.executionFailures - before.executionFailures, 2);
    assert.equal(after.successCalls - before.successCalls, 2);
    assert.equal(after.streamCalls - before.streamCalls, 2);
  });

  it("consumes the minimal production response", async () => {
    const result = await model("success").doGenerate({
      prompt: [{ role: "system", content: "hello" }],
    });

    assert.deepEqual(result.content, [{ type: "text", text: "hello from Go" }]);
    assert.deepEqual(result.finishReason, { unified: "stop", raw: "test-stop" });
    assert.deepEqual(result.usage, {
      inputTokens: { total: 2, noCache: 1, cacheRead: 1, cacheWrite: 0 },
      outputTokens: { total: 1, text: 1, reasoning: 0 },
    });
    assert.deepEqual(result.warnings, [{ type: "other", message: "server warning" }]);
    assert.deepEqual(result.response?.body, {
      warnings: [{ type: "other", message: "server warning" }],
      response: { id: "private-response", modelId: "private-backend-model" },
      content: [{ type: "text", text: "hello from Go" }],
      finishReason: { unified: "stop", raw: "test-stop" },
      usage: {
        inputTokens: { total: 2, noCache: 1, cacheRead: 1, cacheWrite: 0 },
        outputTokens: { total: 1, text: 1, reasoning: 0 },
      },
    });
    assert.equal((await stats()).successCalls > 0, true);
  });

  it("maps representative failures", async () => {
    // An ordinary body header is carried; a credential-bearing one is refused,
    // because providers apply call headers after their own authorization header.
    const carried = await model("success").doGenerate({
      prompt: [],
      headers: { "x-body-header": "carried" },
    });
    assert.deepEqual(carried.content, [{ type: "text", text: "hello from Go" }]);
    await assert.rejects(
      async () => await model("success").doGenerate({
        prompt: [],
        headers: { authorization: "Bearer caller-controlled" },
      }),
      (error: unknown) => GatewayInvalidRequestError.isInstance(error),
    );
    await assert.rejects(
      async () => await model("missing").doGenerate({ prompt: [] }),
      (error: unknown) => GatewayModelNotFoundError.isInstance(error),
    );
  });

  it("propagates cancellation", async () => {
    const initial = await stats();
    const controller = new AbortController();
    const pending = model("blocking").doGenerate({ prompt: [], abortSignal: controller.signal });
    await waitFor(async () => (await stats()).blockingCalls > initial.blockingCalls ? true : undefined, 2_000);

    controller.abort();
    await assert.rejects(async () => await pending);
    await waitFor(async () => (await stats()).cancellations > initial.cancellations ? true : undefined, 2_000);
  });
});

describe("structured output through both Gateway clients", () => {
  const schema = {
    type: "object" as const,
    properties: { value: { type: "string" as const } },
    required: ["value"],
    additionalProperties: false,
    "x-extra": [null, false, "☃", 9007199254740992],
  };

  it("preserves JSON mode, schemas and name presence on direct and mapped fallback routes", async () => {
    for (const modelID of ["structured", "structured-fallback"]) {
      const client = createGateway({
        apiKey: "test", baseURL: `${baseURL}/function-tools`,
        headers: { "x-access-token": "function-test-token" },
      })(modelID);
      for (const mode of ["generate", "stream"] as const) {
        for (const responseSchema of [undefined, schema]) {
          for (const name of [undefined, "", "answer"]) {
            for (const description of [undefined, "", "description ☃"]) {
              const responseFormat = { type: "json" as const, schema: responseSchema, name, description };
              const options = { prompt: [], responseFormat };
              for (const language of ["typescript", "go"]) {
                if (language === "go") {
                  const result = await captureGoClient(goClientBinary, {
                    baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token",
                    modelID, mode, options,
                  });
                  assert.equal(result.error, undefined);
                  if (mode === "generate") {
                    assert.equal(result.result.content[0].text, '{"value":"ok"}');
                  } else {
                    assert.equal(result.parts.filter((part: any) => part.type === "text-delta")
                      .map((part: any) => part.delta).join(""), '{"value":"ok"}');
                  }
                } else if (mode === "generate") {
                  const result = await client.doGenerate(options);
                  assert.equal((result.content[0] as any).text, '{"value":"ok"}');
                  assert.equal(result.finishReason.unified, "stop");
                } else {
                  const parts = await collect((await client.doStream(options)).stream);
                  assert.equal(parts.filter((part: any) => part.type === "text-delta")
                    .map((part: any) => part.delta).join(""), '{"value":"ok"}');
                  assert.equal(parts.at(-1)?.type, "finish");
                }
                const captured = await (await fetch(`${baseURL}/providerwire-v4/options`)).json();
                assert.deepEqual(captured.responseFormat, JSON.parse(JSON.stringify({
                  ...responseFormat, description: description || undefined,
                })), `${language}/${modelID}/${mode}`);
              }
            }
          }
        }
      }
    }
  });

  it("leaves final validation with high-level clients", async () => {
    for (const modelID of ["structured", "structured-fallback", "structured-invalid"]) {
      const client = createGateway({
        apiKey: "test", baseURL: `${baseURL}/function-tools`,
        headers: { "x-access-token": "function-test-token" },
      })(modelID);
      const output = Output.object({
        schema: jsonSchema<{ value: string }>(schema, {
          validate: value => typeof (value as any)?.value === "string"
            ? { success: true, value: value as { value: string } }
            : { success: false, error: new Error("invalid value") },
        }),
        name: "",
      });
      if (modelID === "structured-invalid") {
        await assert.rejects(generateText({ model: client, prompt: "object", output, maxRetries: 0 }));
        const result = streamText({ model: client, prompt: "object", output, maxRetries: 0 });
        await assert.rejects(Promise.resolve(result.output));
      } else {
        const unary = await generateText({ model: client, prompt: "object", output, maxRetries: 0 });
        assert.deepEqual(unary.output, { value: "ok" });
        const streaming = streamText({ model: client, prompt: "object", output, maxRetries: 0 });
        assert.deepEqual(await streaming.output, { value: "ok" });
      }
    }
  });
});

it("both clients reach native Responses with structured names, schemas and fallback", async () => {
  for (const modelID of ["native", "native-fallback", "native-invalid"]) {
    const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/native-structured` })(modelID);
    for (const mode of ["generate", "stream"] as const) {
      for (const name of [undefined, "", "answer"]) {
        for (const language of ["typescript", "go"]) {
          const responseFormat = {
            type: "json" as const, name,
            schema: {
              type: "object" as const, properties: { value: { type: "string" as const } },
              required: ["value"], additionalProperties: false,
            },
          };
          const options = { prompt: [], responseFormat, providerOptions: { openai: { strictJsonSchema: false } } };
          if (language === "go") {
            const result = await captureGoClient(goClientBinary, {
              baseURL: `${baseURL}/native-structured`, accessToken: "test", modelID, mode, options,
            });
            if (modelID === "native-invalid") {
              assert.ok(result.error);
            } else {
              assert.equal(result.error, undefined);
              if (mode === "stream") assert.equal(result.parts.at(-1).type, "finish");
              else assert.equal(result.result.content[0].text, '{"value":"ok"}');
            }
          } else {
            const invoke = async () => mode === "generate"
              ? client.doGenerate(options)
              : collect((await client.doStream(options)).stream);
            if (modelID === "native-invalid") await assert.rejects(invoke);
            else await invoke();
          }
          const requests = await (await fetch(`${baseURL}/native-structured/requests`)).json();
          assert.equal(requests.length, modelID === "native-fallback" ? 2 : 1);
          for (const request of requests) {
            assert.deepEqual(request.text.format, {
              type: "json_schema", name: name ?? "response", schema: responseFormat.schema, strict: false,
            });
          }
        }
      }
    }
  }
});


it("both clients retain event-local structured errors without replay or lost continuation", async () => {
  const before = await stats();
  const options = { prompt: [], responseFormat: { type: "json" as const, name: "" } };
  const client = model("structured-committed");
  const parts = await collect((await client.doStream(options)).stream);
  for (const part of parts) assert.equal(validateStreamEvent(part), true, JSON.stringify(validateStreamEvent.errors));
  assert.deepEqual(parts.map(part => part.type), ["stream-start", "text-start", "text-delta", "error", "text-delta", "text-end", "finish"]);
  const event = parts[3] as any;
  assert.equal(event.error.statusCode, 424);
  const execution = event.error.data.providerMetadata.gateway.execution;
  assert.deepEqual(execution.attempts, [{ providerInstance: "selected", provider: "test", modelId: "private-structured-committed", outcome: "selected" }]);
  assert.deepEqual(event.error.data.nativeError, { message: "event detail", type: "schema_error", code: 17, statusCode: 400 });
  assert.deepEqual((parts.at(-1) as any).providerMetadata.gateway.execution, execution);
  const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/providerwire-v4`, accessToken: "test", modelID: "structured-committed", mode: "stream", options });
  assert.equal(go.error, undefined);
  assert.deepEqual(go.parts.map((part: any) => part.type), parts.map(part => part.type));
  const goError = go.parts[3].error;
  assert.equal(goError.statusCode, 424);
  assert.deepEqual(goError.data, event.error.data);
  assert.equal(go.parts.filter((part: any) => part.type === "text-delta").map((part: any) => part.delta).join(""), '{"value":"ok"}');
  assert.deepEqual(go.partMetadata.at(-1).gateway.execution, execution);
  const high = streamText({ model: client, prompt: "structured", output: Output.json(), maxRetries: 0, onError: () => {} });
  const highParts = [];
  for await (const part of high.fullStream) highParts.push(part);
  const highError = highParts.find(part => part.type === "error") as any;
  assert.deepEqual(highError.error.data.data, event.error.data);
  assert.deepEqual(await high.output, { value: "ok" });
  const after = await stats();
  assert.equal(after.streamCalls - before.streamCalls, 3, "one selected physical invocation per client call, no fallback replay");
});


describe("unary structured output selection through the real handler", () => {
  it("preserves absent, empty and selected values in both clients without filtering content", async () => {
    for (const [modelID, expected] of [["selection-present", '{"ok":true}'], ["selection-empty", ""], ["selection-absent", undefined]] as const) {
      const client = createGateway({ apiKey: "test", baseURL: `${baseURL}/function-tools`, headers: { "x-access-token": "function-test-token" } })(modelID);
      const ts = await client.doGenerate({ prompt: [] });
      const go = await captureGoClient(goClientBinary, { baseURL: `${baseURL}/function-tools`, accessToken: "function-test-token", modelID, mode: "generate", options: { prompt: [] } });
      assert.equal(go.error, undefined);
      assert.equal(ts.structuredOutputText, expected);
      assert.equal(go.result.structuredOutputText, expected);
      assert.deepEqual(go.result.content, ts.content);
      assert.deepEqual(ts.content, [{ type: "text", text: "draft" }, { type: "text", text: '{"ok":true}' }]);
      assert.equal(validateUnarySuccess(ts.response!.body), true, JSON.stringify(validateUnarySuccess.errors));
      for (const invalid of [null, 0, false, {}, []]) {
        assert.equal(validateUnarySuccess({ ...(ts.response!.body as object), structuredOutputText: invalid }), false);
      }
      if (expected) {
        const generated = await generateText({ model: client, prompt: "test", output: Output.json() });
        assert.deepEqual(generated.output, { ok: true });
        assert.equal(generated.text, 'draft{"ok":true}');
      }
    }
  });
});
