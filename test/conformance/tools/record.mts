#!/usr/bin/env tsx

import { randomUUID } from "node:crypto";
import { isDeepStrictEqual, parseArgs } from "node:util";
import {
  createServer,
  request as httpRequest,
  type IncomingHttpHeaders,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import { Agent as HTTPSAgent, globalAgent as httpsAgent, request as httpsRequest } from "node:https";
import {
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { createAnthropic } from "@ai-sdk/anthropic";
import { createOpenAI } from "@ai-sdk/openai";
import { createAmazonBedrock } from "@ai-sdk/amazon-bedrock";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import { convertToModelMessages, streamText, stepCountIs } from "ai";
import { captureBedrockFixture } from "./bedrock-framing.mts";
import { replayInputFiles } from "./replay.mts";
import { acquisitionFiles, acquisitionMetadataFile, acquisitionRequestFile, acquisitionSDKFile, anthropicMessages, digest,
  isResponsesSelector, officialClientPin, officialProfile, officialProfileRoot, officialResponseLimit, officialStreamValues, officialUnaryValue,
  openAIChat, openAICompletedResponses, openAIResponses, type OfficialProtocol } from "./official-profile.mts";
import { checkCompletedResponsesAcquisition, checkCompletedResponsesNative, completedResponsesCase, completedResponsesFileLimits,
  completedResponsesOutputBudget, completedResponsesRequest, isCompletedResponsesSelector, responsesRequestLimit, runCompletedResponses,
  type CompletedResponsesSelector } from "./responses-completed-case.mts";
import { captureCompletedResponse, type CompletedResponseCapture } from "./responses-completed.mts";
import { captureIncompleteResponse } from "./responses-incomplete.mts";
import { verifyResponsesReferenceVersion } from "./responses-sdk.mts";
import { checkResponsesAcquisition, checkResponsesNativeCase, responsesClient, responsesConfig, responsesDirectory,
  responsesRequest, responsesSelector } from "./responses-output-limit-case.mts";
import {
  type RequestSnapshot,
  type TestCase,
  buildMessages,
  buildOutput,
  buildStreamTextOptions,
  buildTools,
  createSourceIdNormalizer,
  loadConfig,
  parseConfig,
  mockId,
  normalizeRequestSnapshot,
  readParsedOutput,
  requiredOutputError,
  writeRequestSnapshots,
} from "./common.mts";
import { isStreamingInput } from "./fixture-inventory.mts";

const __dirname = dirname(fileURLToPath(import.meta.url));
const CONFORMANCE_ROOT = resolve(__dirname, "..");

// --- Provider Base URLs ---

const openAIOrigin = "https://api.openai.com";
const proxyOwnedHeaders = new Set(["authorization", "x-api-key", "host", "content-type", "content-length", "transfer-encoding", "connection", "accept-encoding"]);

const PROVIDER_BASE_URLS: Record<string, string> = {
  anthropic: "https://api.anthropic.com",
  openai: openAIOrigin,
  "openai-compatible": openAIOrigin,
  // Bedrock uses a different recording path (custom fetch wrapper) because
  // SigV4 signing depends on the exact URL hostname. The proxy approach
  // breaks signing; see startBedrockFetchCapture below.
};

// --- Recording Proxy ---

export function compatibleRecordingEndpoint(env: NodeJS.ProcessEnv) {
  let url: URL;
  try { url = new URL(env.OPENAI_COMPATIBLE_BASE_URL ?? openAIOrigin); }
  catch { throw new Error("invalid OpenAI-compatible recording endpoint"); }
  if (url.protocol !== "https:" || url.username || url.password || !["/", "/v1", "/v1/"].includes(url.pathname) || url.search || url.hash) {
    throw new Error("OpenAI-compatible recording requires an HTTPS provider origin, optionally ending in /v1, without query, fragment or credentials");
  }
  const apiKey = env.OPENAI_COMPATIBLE_API_KEY || (url.origin === openAIOrigin ? env.OPENAI_API_KEY : undefined);
  if (!apiKey) throw new Error("OpenAI-compatible recording requires OPENAI_COMPATIBLE_API_KEY (OPENAI_API_KEY is only valid for api.openai.com)");
  return { target: url.origin, apiKey };
}

const standardHTTPSAgentOptions = new Set([
  "keepAlive", "keepAliveMsecs", "maxSockets", "maxFreeSockets", "maxTotalSockets", "scheduling", "timeout", "proxyEnv",
  "defaultPort", "protocol", "noDelay", "path", "rejectUnauthorized",
]);

function responsesNativeTransport() {
  const env = process.env;
  const pairs = [["HTTPS_PROXY", "https_proxy"], ["HTTP_PROXY", "http_proxy"], ["NO_PROXY", "no_proxy"]] as const;
  const { proxyEnv, rejectUnauthorized, defaultPort, protocol, path } = httpsAgent.options;
  const untrustedAgent = Object.getPrototypeOf(httpsAgent) !== HTTPSAgent.prototype ||
    httpsAgent.createConnection !== HTTPSAgent.prototype.createConnection || Object.keys(httpsAgent.options).some(key => !standardHTTPSAgentOptions.has(key)) ||
    rejectUnauthorized === false || (defaultPort !== undefined && defaultPort !== 443) ||
    (protocol !== undefined && protocol !== "https:") || path != null;
  const conflict = pairs.some(([upper, lower]) => env[upper] && env[lower] && env[upper] !== env[lower]);
  const configured = Boolean(env.HTTPS_PROXY || env.https_proxy);
  const otherProxy = env.ALL_PROXY || env.all_proxy || env.HTTP_PROXY || env.http_proxy;
  const mismatchedAgent = proxyEnv && pairs.some(pair => pair.some(key => (proxyEnv[key] ?? "") !== (env[key] ?? "")));
  if (untrustedAgent || conflict || (configured && !proxyEnv) || (!configured && otherProxy) || mismatchedAgent ||
      env.NODE_TLS_REJECT_UNAUTHORIZED === "0" || env.NODE_DEBUG) {
    throw new AcquisitionError("Responses native transport configuration is ambiguous; verify the standard Node HTTPS agent and host egress policy before recording");
  }
  return configured ? "inherited host HTTPS proxy configuration" : "standard Node HTTPS configuration";
}

export async function startRecordingProxy({ provider, operation = "stream", onResponse, onRequest, target = PROVIDER_BASE_URLS[provider], official }: {
  provider: string;
  operation?: "stream" | "generate";
  onResponse: (index: number, body: Buffer) => void;
  onRequest: (index: number, request: RequestSnapshot) => void;
  target?: string;
  official?: { protocol: OfficialProtocol; proxyToken: string; apiKey: string; requests: readonly Record<string, unknown>[];
    completedSelector?: CompletedResponsesSelector };
}) {
  let callIndex = 0;
  let providerStatus: number | undefined;
  const errors: string[] = [];
  if (!target) throw new Error(`No base URL for provider: ${provider}`);
  const targetURL = new URL(target);
  if (targetURL.protocol !== "https:" && targetURL.protocol !== "http:") throw new Error("recording requires an HTTP(S) provider endpoint");
  const unary = operation === "generate";
  const responses = official?.protocol.name === openAIResponses.name;
  const completed = official?.completedSelector;
  const secrets = official ? [official.apiKey, official.proxyToken] : [];
  let previous: CompletedResponseCapture | undefined;
  if ((completed && (!responses || !isCompletedResponsesSelector(completed))) ||
      (responses && (unary || !isDeepStrictEqual(official.protocol, completed ? openAICompletedResponses : openAIResponses)))) {
    throw new Error("Responses acquisition requires its fixed streaming HTTPS profile");
  }
  if (unary && (!official || (provider !== "openai-compatible" && provider !== anthropicMessages.provider))) {
    throw new Error("unsupported official unary recording operation");
  }
  if (official) {
    if (targetURL.protocol !== "https:" || targetURL.href !== official.protocol.origin + "/" || provider !== official.protocol.provider) {
      throw new Error("official recording requires the approved provider HTTPS endpoint");
    }
    if (responses) responsesNativeTransport();
    assertPublicRecordingContent(official.requests, secrets);
  }
  const protocolHeaders = Object.entries(official?.protocol.requestHeaders ?? {}).map(([name, value]) => [name.toLowerCase(), value] as const);
  if (protocolHeaders.some(([name]) => proxyOwnedHeaders.has(name)) || new Set(protocolHeaders.map(([name]) => name)).size !== protocolHeaders.length) {
    throw new Error("official recording protocol headers conflict with proxy-owned headers or each other");
  }

  const server = createServer(
    (clientReq: IncomingMessage, clientRes: ServerResponse) => {
      const currentIndex = callIndex++;
      const requestChunks: Buffer[] = [];
      let length = 0;

      clientReq.on("error", () => { errors.push(`recording request ${currentIndex + 1} was interrupted`); clientRes.destroy(); });
      clientReq.on("data", (chunk: Buffer) => {
        length += chunk.length;
        if (responses && length > responsesRequestLimit) {
          errors.push("official Responses request exceeded the byte limit");
          clientReq.destroy();
          return;
        }
        requestChunks.push(chunk);
      });
      clientReq.on("end", () => {
        if (responses && length > responsesRequestLimit) return;
        const sdkBody = Buffer.concat(requestChunks);
        const approved = official?.requests[currentIndex];
        const requestBody = approved ? Buffer.from(JSON.stringify(approved)) : sdkBody;
        const headers: IncomingHttpHeaders = official ? {
          [official.protocol.credential]: official.protocol.credential === "authorization" ? `Bearer ${official.apiKey}` : official.apiKey,
          "content-type": "application/json", "content-length": String(requestBody.length),
        } : { ...clientReq.headers };
        delete headers.host;
        delete headers["accept-encoding"];
        headers.host = targetURL.host;
        try {
          if (official) {
            const raw = responses ? new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(sdkBody) : sdkBody.toString("utf8");
            if (responses) {
              assertPublicRecordingContent(raw, secrets);
              assertPublicJSONStrings(raw, secrets);
            }
            const received = JSON.parse(raw);
            assertPublicRecordingContent(received, secrets);
            if (!approved || clientReq.method !== "POST" || clientReq.url !== official.protocol.path ||
                clientReq.headers.authorization !== `Bearer ${official.proxyToken}` || !isDeepStrictEqual(received, approved)) {
              throw new Error("official SDK request did not match the authorized request");
            }
            if (responses) {
              const expected = completed ? completedResponsesRequest(completed, currentIndex, previous)
                : currentIndex === 0 ? responsesRequest() : undefined;
              if (!expected || errors.length || !isDeepStrictEqual(received, expected) || requestBody.length > responsesRequestLimit ||
                  clientReq.headers["x-api-key"] !== undefined || clientReq.headers["content-type"] !== "application/json") {
                throw new Error("Responses request did not match the public streaming profile");
              }
              responsesNativeTransport();
            }
            if (official.protocol.name === anthropicMessages.name && clientReq.headers["anthropic-beta"] !== undefined &&
                !protocolHeaders.some(([name]) => name === "anthropic-beta")) {
              throw new Error("official Messages SDK sent an undeclared beta header");
            }
            for (const [name, expected] of protocolHeaders) {
              if (clientReq.headers[name] !== expected) throw new Error("official SDK request did not match the required protocol headers");
              headers[name] = clientReq.headers[name];
            }
          }
          onRequest(currentIndex, normalizeRequestSnapshot(provider, { method: clientReq.method, url: clientReq.url, headers }, requestBody.toString("utf8")));
        } catch (err) {
          errors.push(official ? `official ${responses ? "Responses" : "Chat"} request failed local admission` : String(err));
          clientRes.writeHead(400);
          clientRes.end("Invalid request snapshot");
          return;
        }

        const isHttps = targetURL.protocol === "https:";
        const reqFn = isHttps ? httpsRequest : httpRequest;

        const proxyReq = reqFn(
          {
            hostname: targetURL.hostname,
            port: targetURL.port || (isHttps ? 443 : 80),
            path: official?.protocol.path ?? clientReq.url ?? "",
            method: clientReq.method,
            headers,
            ...(official ? { rejectUnauthorized: true } : {}),
          },
          (proxyRes) => {
            const status = proxyRes.statusCode ?? 0;
            if (official) providerStatus = status;
            if (status >= 300 && status < 400) {
              errors.push(`provider redirect refused (HTTP ${status})`);
              proxyRes.destroy();
              clientRes.writeHead(502).end("Provider redirect refused");
              return;
            }
            const mediaType = proxyRes.headers["content-type"]?.split(";", 1)[0].trim().toLowerCase();
            const encoding = proxyRes.headers["content-encoding"]?.toLowerCase();
            if (official && (status !== 200 || mediaType !== (unary ? "application/json" : "text/event-stream") ||
                proxyRes.headers["content-range"] !== undefined || (encoding !== undefined && encoding !== "identity"))) {
              errors.push("provider did not return a successful native response");
              proxyRes.destroy();
              clientRes.writeHead(502).end("Provider did not return a successful native response");
              return;
            }
            const responseChunks: Buffer[] = [];

            if (!responses) clientRes.writeHead(proxyRes.statusCode ?? 502, proxyRes.headers);
            proxyRes.on("error", () => { errors.push(`provider response ${currentIndex + 1} was interrupted`); clientRes.destroy(); });

            if (official && !unary) {
              relayOfficialStream(proxyRes, clientRes, body => onResponse(currentIndex, body), error => errors.push(error), official.protocol.terminal,
                responses ? (body, values) => {
                  const raw = body.toString("utf8");
                  assertPublicRecordingContent(raw, secrets);
                  for (const line of raw.split("\n")) {
                    if (line.startsWith("data: ")) assertPublicJSONStrings(line.slice(6), secrets);
                  }
                  assertPublicRecordingContent(values, secrets);
                  if (completed) {
                    const native = checkCompletedResponsesNative(completed, currentIndex, values);
                    assertPublicRecordingContent(native, secrets);
                    if (native.response.id === previous?.response.id) throw new Error("completed Responses continuation reused a response ID");
                    previous = native;
                  } else assertPublicRecordingContent(checkResponsesNativeCase(values), secrets);
                } : undefined);
              return;
            }
            let received = 0;
            proxyRes.on("data", (chunk: Buffer) => {
              received += chunk.length;
              if (unary && received > officialResponseLimit) {
                errors.push("official unary response exceeded the capture limit");
                proxyRes.destroy();
                clientRes.destroy();
                return;
              }
              responseChunks.push(chunk);
            });
            clientRes.on("close", () => {
              if (!clientRes.writableFinished) proxyRes.destroy();
            });
            proxyRes.on("end", () => {
              const body = Buffer.concat(responseChunks);
              if (unary) {
                try {
                  if (!proxyRes.complete) throw new Error("incomplete HTTP response");
                  officialUnaryValue(body, official?.protocol.terminal);
                  onResponse(currentIndex, body);
                }
                catch { errors.push("provider did not return a complete native unary response"); clientRes.destroy(); return; }
                clientRes.end(body);
              } else if (proxyRes.complete && status === 200 && mediaType === "text/event-stream" &&
                         (encoding === undefined || encoding === "identity")) {
                onResponse(currentIndex, body);
              }
            });
            if (!unary) proxyRes.pipe(clientRes);
          }
        );

        proxyReq.on("error", err => {
          const code = (err as NodeJS.ErrnoException).code;
          errors.push(`provider connection failed${code && /^[A-Z0-9_]+$/.test(code) ? ` (${code})` : ""}`);
          if (clientRes.headersSent) clientRes.destroy();
          else clientRes.writeHead(502).end("Proxy error");
        });
        clientRes.on("close", () => {
          if (!clientRes.writableFinished) proxyReq.destroy();
        });

        proxyReq.write(requestBody);
        proxyReq.end();
      });
    }
  );

  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => { server.removeListener("error", reject); resolve(); });
  });
  const { port } = server.address() as { port: number };
  let closed: Promise<void> | undefined;
  return {
    port, errors,
    get requestCount() { return callIndex; },
    get providerStatus() { return providerStatus; },
    close: () => closed ??= new Promise<void>((resolve, reject) => {
      server.close(error => error ? reject(error) : resolve());
      if (official) server.closeAllConnections();
    }),
  };
}

export function relayOfficialStream(upstream: IncomingMessage, sdk: ServerResponse, capture: (body: Buffer) => void, fail: (error: string) => void,
  terminal: OfficialProtocol["terminal"] = "done", beforeRelay?: (body: Buffer, values: unknown[]) => void) {
  const dialect = terminal.startsWith("response.") ? "Responses" : "Chat";
  const chunks: Buffer[] = [];
  let length = 0;
  upstream.on("data", (chunk: Buffer) => {
    length += chunk.length;
    if (length > officialResponseLimit) {
      fail(`official ${dialect} response exceeded the capture limit`);
      upstream.destroy();
      sdk.destroy();
      return;
    }
    chunks.push(chunk);
  });
  upstream.on("end", () => {
    const body = Buffer.concat(chunks);
    try {
      if (!upstream.complete) throw new Error("incomplete HTTP response");
      const values = officialStreamValues(body, terminal);
      if (beforeRelay) {
        beforeRelay(body, values);
        sdk.writeHead(200, { "content-type": "text/event-stream" });
      }
      capture(body);
      sdk.end(body);
    } catch {
      fail(`official ${dialect} stream did not complete native SSE capture`);
      sdk.destroy();
    }
  });
}

// makeBedrockFetchTap returns a fetch implementation that delegates to the
// real fetch (so SigV4 signing stays valid against bedrock-runtime) and tees
// the response body into a capture stream reported to onResponse on stream
// completion. Used in place of the HTTP proxy for Bedrock recording because
// SigV4 signs the request URL — proxying through 127.0.0.1 breaks the
// canonical request hash.
export function makeBedrockFetchTap(
  onResponse: (index: number, body: string) => void,
  onRequest: (index: number, request: RequestSnapshot) => void,
  fixture = "Bedrock recording",
  onCaptureError?: (error: Error) => void,
): { fetch: typeof fetch; waitForCaptures: () => Promise<void> } {
  let callIndex = 0;
  const capturePromises: Promise<void>[] = [];
  const tappedFetch = async (
    input: RequestInfo | URL,
    init?: RequestInit,
  ): Promise<Response> => {
    const idx = callIndex++;

    // Capture the request snapshot from the outbound fetch before delegating
    // to the real Bedrock endpoint. SigV4 is left untouched because we forward
    // the original input/init unchanged.
    try {
      const url = new URL(
        typeof input === "string" || input instanceof URL ? input.toString() : input.url
      );
      const method =
        init?.method ??
        (typeof input === "object" && "method" in input ? input.method : "GET");
      const headers: Record<string, string> = {};
      new Headers(init?.headers ?? (typeof input === "object" && "headers" in input ? input.headers : undefined)).forEach(
        (value, key) => {
          headers[key] = value;
        }
      );
      const bodyText =
        typeof init?.body === "string" ? init.body : init?.body ? String(init.body) : "";
      onRequest(
        idx,
        normalizeRequestSnapshot(
          "bedrock",
          { method, url: url.pathname + url.search, headers },
          bodyText
        )
      );
    } catch (err) {
      console.error(`  Bedrock request snapshot error: ${err}`);
    }

    const realResponse = await fetch(input, init);
    const [forwardStream, captureStream] = realResponse.ok && realResponse.body
      ? realResponse.body.tee()
      : [realResponse.body, null];
    const capturePromise = (async () => {
      try {
        if (!realResponse.ok) throw new Error(`HTTP ${realResponse.status}`);
        if (!captureStream) throw new Error("frame 1 (byte 0): missing response body");
        onResponse(idx, await captureBedrockFixture(captureStream));
      } catch (cause) {
        const error = new Error(`${fixture}, step ${idx + 1}: ${cause}`, { cause });
        onCaptureError?.(error);
        throw error;
      }
    })();
    capturePromise.catch(() => {});
    capturePromises.push(capturePromise);
    return new Response(forwardStream, {
      status: realResponse.status,
      statusText: realResponse.statusText,
      headers: realResponse.headers,
    });
  };
  return {
    fetch: tappedFetch,
    waitForCaptures: () => Promise.all(capturePromises).then(() => undefined),
  };
}

// --- Test Case Discovery (recorded/ only) ---

function discoverRecordedCases(): TestCase[] {
  const cases: TestCase[] = [];

  for (const entry of readdirSync(CONFORMANCE_ROOT, { withFileTypes: true })) {
    if (!entry.isDirectory() || entry.name === "tools") continue;
    const providerName = entry.name;
    const recordedDir = join(CONFORMANCE_ROOT, providerName, "recorded");
    if (!existsSync(recordedDir)) continue;

    for (const tcEntry of readdirSync(recordedDir, { withFileTypes: true })) {
      if (!tcEntry.isDirectory()) continue;
      const dir = join(recordedDir, tcEntry.name);
      if (!existsSync(join(dir, "config.yaml"))) continue;

      cases.push({
        name: `${providerName}/recorded/${tcEntry.name}`,
        dir,
        provider: providerName,
      });
    }
  }

  return cases;
}

// --- Record ---

const recordingPlaceholderPattern = /\$\{([A-Z][A-Z0-9_]*)\}/g;

export function resolveRecordingPlaceholders<T>(value: T): {
  value: T;
  replacements: Map<string, string>;
} {
  const replacements = new Map<string, string>();

  function resolveValue(current: unknown): unknown {
    if (typeof current === "string") {
      const environmentNames = [
        ...current.matchAll(recordingPlaceholderPattern),
      ].map(match => match[1]);
      if (environmentNames.length === 0) return current;

      let resolved = current;
      for (const name of environmentNames) {
        const environmentValue = process.env[name];
        if (!environmentValue) {
          throw new Error(`Missing recording environment variable: ${name}`);
        }
        resolved = resolved.replaceAll(`\${${name}}`, environmentValue);
      }
      replacements.set(resolved, current);
      return resolved;
    }
    if (Array.isArray(current)) return current.map(resolveValue);
    if (current !== null && typeof current === "object") {
      return Object.fromEntries(
        Object.entries(current).map(([key, child]) => [key, resolveValue(child)]),
      );
    }
    return current;
  }

  return { value: resolveValue(value) as T, replacements };
}

export function normalizeRecordingValue(value: unknown, replacements: Map<string, string>): unknown {
  if (typeof value === "string") {
    let normalized = value;
    for (const [actual, placeholder] of replacements) {
      normalized = normalized.replaceAll(actual, placeholder);
    }
    return normalized;
  }
  if (Array.isArray(value)) {
    return value.map(child => normalizeRecordingValue(child, replacements));
  }
  if (value !== null && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value).map(([key, child]) => [
        key,
        normalizeRecordingValue(child, replacements),
      ]),
    );
  }
  return value;
}

function normalizeRecordingSnapshot(
  snapshot: RequestSnapshot,
  replacements: Map<string, string>,
): RequestSnapshot {
  return normalizeRecordingValue(snapshot, replacements) as RequestSnapshot;
}

export function commitRecording(dir: string, writeStagedFiles: (stageDir: string) => void, operation: "stream" | "acquisition" = "stream"): void {
  const stageDir = mkdtempSync(join(dir, ".recording-"));
  const backupDir = join(stageDir, "backup");
  const isManaged = (name: string) => operation === "acquisition"
    ? acquisitionFiles.includes(name) || name === "input.response.json" || /^input(?:-\d+)?\.sse$/.test(name)
    : /^input(?:-\d+)?\.(?:chunks\.txt|sse)$/.test(name) || name === "expected.jsonl" || name === "expected-requests.jsonl";
  let removeStage = true;

  try {
    writeStagedFiles(stageDir);
    const staged = readdirSync(stageDir, { withFileTypes: true }).filter(entry => isManaged(entry.name));
    const stagedNames = staged.map(entry => entry.name);
    try {
      const inputs = replayInputFiles(stageDir);
      const complete = operation === "acquisition"
        ? acquisitionFiles.every(name => stagedNames.includes(name))
        : stagedNames.includes("expected.jsonl") && stagedNames.includes("expected-requests.jsonl");
      const inputFormatMatches = operation === "acquisition"
        ? inputs.every(name => name.endsWith(".sse") || name === "input.response.json") : inputs[0] !== "input.response.json";
      if (!inputFormatMatches || staged.some(entry => !entry.isFile()) || !complete) {
        throw new Error(`fixture inputs or expectations do not match operation: ${operation}`);
      }
    } catch (cause) {
      throw new Error("recording did not stage a complete fixture set", { cause });
    }

    const destination = readdirSync(dir, { withFileTypes: true });
    if (operation === "acquisition" && destination.some(({ name }) => name !== "config.yaml" && name !== basename(stageDir))) {
      throw new Error("official acquisition requires a fresh case directory; refusing to replace evidence");
    }
    const managed = destination.filter(entry => isManaged(entry.name));
    if (destination.some(({ name }) => name === "input.response.json" || (isStreamingInput(name) && !isManaged(name)))) {
      throw new Error(`${dir}: incompatible existing replay inputs`);
    }
    const nonFile = managed.find(entry => !entry.isFile());
    if (nonFile) throw new Error(`${dir}: ${nonFile.name} is not a regular file`);
    mkdirSync(backupDir);
    const existingNames = managed.map(entry => entry.name);
    const movedBackups: string[] = [];
    const committed: string[] = [];
    try {
      for (const name of existingNames) {
        renameSync(join(dir, name), join(backupDir, name));
        movedBackups.push(name);
      }
      for (const name of stagedNames) {
        renameSync(join(stageDir, name), join(dir, name));
        committed.push(name);
      }
    } catch (err) {
      const rollbackErrors: unknown[] = [];
      for (const name of committed) {
        try {
          rmSync(join(dir, name), { force: true });
        } catch (rollbackErr) {
          rollbackErrors.push(rollbackErr);
        }
      }
      for (const name of movedBackups.reverse()) {
        try {
          renameSync(join(backupDir, name), join(dir, name));
        } catch (rollbackErr) {
          rollbackErrors.push(rollbackErr);
        }
      }
      if (rollbackErrors.length > 0) {
        removeStage = false;
        throw new AggregateError(
          [err, ...rollbackErrors],
          `recording rollback failed; recovery files remain in ${stageDir}`,
        );
      }
      throw err;
    }
  } finally {
    if (removeStage) {
      try { rmSync(stageDir, { force: true, recursive: true }); }
      catch { console.warn(`recording staging cleanup failed; files remain in ${stageDir}`); }
    }
  }
}

export async function recordTestCase(tc: TestCase, options: NodeJS.ProcessEnv | string = process.env): Promise<void> {
  const env = typeof options === "string" ? {} : options;
  const config = loadConfig(tc.dir);
  if (tc.provider === "openai-compatible" && Object.keys(config.headers ?? {}).some(name => name.toLowerCase() === "authorization")) {
    throw new Error("compatible recording does not accept Authorization overrides in fixture headers");
  }
  const resolved = resolveRecordingPlaceholders(config);
  if (resolved.value.operation === "generate") throw new Error("recording operation: generate is not supported");
  const cfg = { ...resolved.value, maxRetries: resolved.value.maxRetries ?? 0 };
  if (!cfg.prompt && !cfg.messages && !cfg.uiMessages) {
    console.error(`  SKIP: no prompt or messages in config (required for recording)`);
    return;
  }

  const compatible = tc.provider === "openai-compatible" && typeof options !== "string" ? compatibleRecordingEndpoint(env) : undefined;
  const fixtures = new Map<number, string | Buffer>();
  const requestSnapshots: Map<number, RequestSnapshot> = new Map();

  let port = 0;
  let close: () => Promise<void> = async () => {};
  let waitForCaptures: () => Promise<void> = async () => {};
  let bedrockFetch: typeof fetch | undefined;
  let proxy: Awaited<ReturnType<typeof startRecordingProxy>> | undefined;
  const bedrockAbort = tc.provider === "bedrock" ? new AbortController() : undefined;
  const captureFailure = bedrockAbort ? Promise.withResolvers<never>() : undefined;
  if (bedrockAbort && captureFailure) {
    // Bedrock cannot use a host-changing HTTP proxy because SigV4 binds
    // the signature to the URL host. Use a fetch tap instead.
    const tap = makeBedrockFetchTap(
      (index, body) => {
        fixtures.set(index, body);
      },
      (index, request) => {
        requestSnapshots.set(
          index,
          normalizeRecordingSnapshot(request, resolved.replacements),
        );
      },
      tc.dir,
      error => {
        captureFailure.reject(error);
        bedrockAbort.abort(error);
      },
    );
    bedrockFetch = tap.fetch;
    waitForCaptures = tap.waitForCaptures;
  } else {
    proxy = await startRecordingProxy({
      provider: tc.provider, target: typeof options === "string" ? options : compatible?.target,
      onResponse: (index, body) => { fixtures.set(index, body); },
      onRequest: (index, request) => { requestSnapshots.set(index, normalizeRecordingSnapshot(request, resolved.replacements)); },
    });
    port = proxy.port;
    close = proxy.close;
  }

  try {
    const providerFactory: Record<string, (model: string, port: number) => any> = {
      anthropic: (modelId, p) => {
        const provider = createAnthropic({
          baseURL: `http://127.0.0.1:${p}/v1`,
          apiKey: process.env.ANTHROPIC_API_KEY ?? "",
        });
        return provider(modelId);
      },
      openai: (modelId, p) => {
        const provider = createOpenAI({
          baseURL: `http://127.0.0.1:${p}/v1`,
          apiKey: process.env.OPENAI_API_KEY ?? "",
        });
        return provider.responses(modelId);
      },
      bedrock: (modelId, _p) => {
        // Bedrock SigV4 binds signatures to the URL host. Instead of
        // routing through a local proxy, we use a custom fetch that
        // delegates to the real Bedrock endpoint and tees the response
        // body for fixture capture.
        const provider = createAmazonBedrock({
          region: process.env.AWS_REGION ?? process.env.AWS_DEFAULT_REGION ?? "us-east-1",
          fetch: bedrockFetch,
        });
        return provider(modelId);
      },
      "openai-compatible": (modelId, p) => {
        const provider = createOpenAICompatible({
          name: "openai-compatible",
          baseURL: `http://127.0.0.1:${p}/v1`,
          apiKey: typeof options === "string" ? "test-api-key" : compatible?.apiKey ?? "",
          includeUsage: true,
          supportsStructuredOutputs: true,
        });
        return provider(modelId);
      },
    };

    const createModel = providerFactory[tc.provider];
    if (!createModel) throw new Error(`Unknown provider: ${tc.provider}`);

    const model = createModel(cfg.model, port);
    const tools = buildTools(cfg.tools, cfg.providerTools);
    const stopWhenStepCount = cfg.stopWhenStepCount ?? 1;
    const messages = cfg.uiMessages
      ? await convertToModelMessages(cfg.uiMessages, { tools })
      : buildMessages(cfg, cfg.prompt ?? "");

    const output = buildOutput(cfg);

    const result = streamText({
      ...buildStreamTextOptions(cfg, {
        model,
        messages,
        prompt: cfg.prompt,
        tools,
        output,
        stopWhen: stepCountIs(stopWhenStepCount),
        generateId: mockId("id"),
      }),
      abortSignal: bedrockAbort?.signal,
    } as Parameters<typeof streamText>[0]);

    const uiStream = result.toUIMessageStream(cfg.streamOptions ?? {});

    const chunks: unknown[] = [];
    const normalizeSourceId =
      tc.provider === "openai" ? createSourceIdNormalizer() : (chunk: unknown) => chunk;
    let streamFailed = false;
    const collect = async () => {
      for await (const chunk of uiStream) {
        streamFailed ||= chunk.type === "error" || chunk.type === "abort";
        chunks.push(normalizeSourceId(chunk));
      }
      await waitForCaptures();
    };
    if (captureFailure) await Promise.race([collect(), captureFailure.promise]);
    else await collect();

    if (tc.provider !== "bedrock" && (streamFailed || (await result.steps).some(
      step => step.finishReason === "error" || step.finishReason === "interrupted",
    ))) {
      throw new Error(`${tc.dir}: provider stream failed; no fixtures replaced`);
    }
    if (proxy?.errors.length) throw new Error(proxy.errors.join("; "));
    const arrived = proxy?.requestCount ?? requestSnapshots.size;
    if (fixtures.size !== requestSnapshots.size || arrived !== requestSnapshots.size) {
      throw new Error(`Captured ${fixtures.size} response(s) for ${requestSnapshots.size} request(s); ${arrived} request arrival(s)`);
    }
    const sortedKeys = [...fixtures.keys()].sort((a, b) => a - b);
    for (let i = 0; i < sortedKeys.length; i++) {
      if (sortedKeys[i] !== i) {
        throw new Error(`Non-contiguous captured response index: ${sortedKeys[i]}`);
      }
    }

    for (const key of sortedKeys) {
      const content = fixtures.get(key)!;
      if (Buffer.isBuffer(content)) {
        if (!/(?:\n\r?\n|\r\r\n)$/.test(content.subarray(-3).toString("latin1"))) {
          throw new Error(`${tc.dir}: step ${key + 1}: recording requires a final LF-terminated blank line`);
        }
      } else if (content.trim() === "") {
        throw new Error(
          `Empty fixture captured for step ${key + 1} — the API likely returned an error`
        );
      }
    }

    const requests = sortedKeys.map((key) => {
      const request = requestSnapshots.get(key);
      if (!request) throw new Error(`Missing request snapshot for step ${key + 1}`);
      return request;
    });
    const jsonl = chunks.map((c) => JSON.stringify(c)).join("\n") + "\n";

    if (cfg.assertOutputValue) {
      const assertionError = requiredOutputError(output ? await readParsedOutput(result) : undefined);
      if (assertionError) throw assertionError;
    }

    commitRecording(tc.dir, stageDir => {
      const suffix = tc.provider === "bedrock" ? ".chunks.txt" : ".sse";
      for (const key of sortedKeys) {
        const name = sortedKeys.length === 1 ? "input" : `input-${key + 1}`;
        writeFileSync(join(stageDir, name + suffix), fixtures.get(key)!);
      }
      writeRequestSnapshots(join(stageDir, "expected-requests.jsonl"), requests);
      writeFileSync(join(stageDir, "expected.jsonl"), jsonl);
    });

    console.log(
      `  OK: ${sortedKeys.length} fixture(s), ${requestSnapshots.size} request(s), ${chunks.length} chunks`
    );
  } finally {
    bedrockAbort?.abort();
    await close();
  }
}

// --- Main ---

function checkAPIKeys(providers: Set<string>): void {
  const keyEnvVars: Record<string, string> = {
    anthropic: "ANTHROPIC_API_KEY",
    openai: "OPENAI_API_KEY",
  };
  const missing: string[] = [];
  for (const p of providers) {
    if (p === "bedrock") {
      // Bedrock relies on AWS env vars or AWS_BEARER_TOKEN_BEDROCK. Surface
      // a hint, but don't require a fixed env var name since the SDK
      // accepts any of the standard credential sources.
      const hasAWS =
        process.env.AWS_BEARER_TOKEN_BEDROCK ||
        (process.env.AWS_ACCESS_KEY_ID && process.env.AWS_SECRET_ACCESS_KEY);
      if (!hasAWS) {
        missing.push(
          "AWS credentials (AWS_BEARER_TOKEN_BEDROCK or AWS_ACCESS_KEY_ID + AWS_SECRET_ACCESS_KEY)"
        );
      }
      continue;
    }
    if (p === "openai-compatible") {
      try { compatibleRecordingEndpoint(process.env); }
      catch (error) { missing.push(String(error)); }
      continue;
    }
    const envVar = keyEnvVars[p];
    if (envVar && !process.env[envVar]) {
      missing.push(`${envVar} (for ${p})`);
    }
  }
  if (missing.length > 0) {
    console.error(`Missing API keys:\n  ${missing.join("\n  ")}`);
    process.exit(1);
  }
}

class AcquisitionError extends Error {}

function assertPublicRecordingContent(content: unknown, secrets: readonly string[]) {
  if (typeof content === "string") {
    if (secrets.some(secret => secret && content.includes(secret)) ||
        /[\w.+-]+@[\w.-]+\.[a-z]{2,}|sk-(?:proj-|svcacct-)?[\w-]{16,}|eyJ[\w-]+\.[\w-]+\.[\w-]+/i.test(content)) {
      throw new AcquisitionError("acquisition failed the local sensitive-content guard");
    }
    if (/^\s*[\[{]/.test(content)) {
      let decoded: unknown;
      try { decoded = JSON.parse(content); }
      catch { return; }
      assertPublicRecordingContent(decoded, secrets);
    }
  } else if (content && typeof content === "object") {
    for (const [key, value] of Object.entries(content)) {
      assertPublicRecordingContent(key, secrets);
      assertPublicRecordingContent(value, secrets);
    }
  }
}

function assertPublicJSONStrings(raw: string, secrets: readonly string[]) {
  const jsonStrings = /"(?:[^"\\\u0000-\u001f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"/g;
  for (const [token] of raw.matchAll(jsonStrings)) {
    const decoded = JSON.parse(token) as string;
    assertPublicRecordingContent(decoded, secrets);
    if (/^\s*[\[{]/.test(decoded)) assertPublicJSONStrings(decoded, secrets);
  }
}

function hasOnlyConfig(dir: string) {
  return readdirSync(dir).every(name => name === "config.yaml");
}

export function readOfficialConfig(path: string, apiKey: string) {
  const configBytes = readFileSync(path);
  const raw = configBytes.toString("utf8");
  assertPublicRecordingContent(raw, [apiKey]);
  const config = parseConfig(raw, "official recording config");
  assertPublicRecordingContent(config, [apiKey]);
  return { configBytes, config };
}

async function recordOfficialChat(selector: string | null, preflight: boolean) {
  if (!selector) throw new AcquisitionError("official Chat recording requires one exact --scenario");
  const apiKey = process.env.OPENAI_API_KEY;
  if (!apiKey) throw new AcquisitionError("OPENAI_API_KEY is absent or empty");
  const chat: typeof import("./gateway-inbound-scenarios.mts") = await import("./gateway-inbound-scenarios.mts");
  const tc = chat.discoverChatCases(officialProfileRoot(CONFORMANCE_ROOT)).find(candidate => candidate.name === selector);
  if (!tc || !hasOnlyConfig(tc.dir)) {
    throw new AcquisitionError("official Chat recording requires one existing fresh config-only case directory");
  }
  const configPath = join(tc.dir, "config.yaml");
  if (!lstatSync(configPath).isFile()) throw new AcquisitionError("official Chat config must be a regular file");
  const { configBytes, config } = readOfficialConfig(configPath, apiKey);
  const { captureChat, chatExchangeCount, chatRequestForRecording, runChatExchanges, verifyChatReferenceVersion } = await import("./gateway-chat-client.mts");
  const version = officialClientPin("openai");
  verifyChatReferenceVersion(version);
  const request = chatRequestForRecording(config);
  assertPublicRecordingContent(request, [apiKey]);
  if (config.model !== "gpt-4.1-mini" || request.model !== config.model ||
      !Number.isSafeInteger(request.max_tokens) || request.max_tokens <= 0 || request.max_tokens > 128 ||
      request.store !== false) {
    throw new AcquisitionError("official Chat request does not match the authorized recording profile");
  }
  if (preflight) {
    console.log(`Official Chat recording preflight passed: ${tc.name}; no request sent`);
    return;
  }
  await acquireOfficialCase({ tc, configBytes, protocol: openAIChat, model: config.model, apiKey, client: { name: "openai-node", version },
    operation: config.operation === "generate" ? "generate" : "stream", count: chatExchangeCount(config),
    async execute(invoke) {
      const capture = await runChatExchanges(config, request, body => invoke(body, captureChat));
      chat.checkChatExchanges(config, capture);
      return capture;
    },
  });
}

async function recordOfficialMessages(selector: string | null, preflight: boolean) {
  if (!selector || !/^anthropic\/recorded\/[a-z0-9][a-z0-9-]*$/.test(selector)) {
    throw new AcquisitionError("official Messages recording requires one exact --scenario anthropic/recorded/<case>");
  }
  const apiKey = process.env.ANTHROPIC_API_KEY;
  if (!apiKey?.trim()) throw new AcquisitionError("ANTHROPIC_API_KEY is absent or empty");
  const root = officialProfileRoot(CONFORMANCE_ROOT);
  const dir = join(root, selector);
  for (const path of [root, join(root, "anthropic"), join(root, "anthropic", "recorded"), dir]) {
    if (!lstatSync(path).isDirectory()) throw new AcquisitionError("official Messages case path must use regular directories");
  }
  const configPath = join(dir, "config.yaml");
  if (!lstatSync(configPath).isFile() || !hasOnlyConfig(dir)) {
    throw new AcquisitionError("official Messages recording requires one fresh config-only case directory");
  }
  const { configBytes, config } = readOfficialConfig(configPath, apiKey);
  const { captureMessages, messagesExchangeCount, messagesProtocolForRequest, messagesRequestForRecording,
    verifyMessagesReferenceVersion } = await import("./gateway-messages-client.mts");
  const { runMessagesExchanges } = await import("./gateway-messages-continuation.mts");
  const { checkDirectMessagesExchanges } = await import("./gateway-messages-fixtures.mts");
  const version = officialClientPin("@anthropic-ai/sdk");
  verifyMessagesReferenceVersion(version);
  const request = messagesRequestForRecording(config);
  assertPublicRecordingContent(request, [apiKey]);
  if (preflight) {
    console.log(`Official Messages recording preflight passed: ${selector}; no request sent`);
    return;
  }
  await acquireOfficialCase({ tc: { name: selector, dir, provider: anthropicMessages.provider }, configBytes,
    protocol: messagesProtocolForRequest(request), model: config.model, apiKey, client: { name: "anthropic-node", version },
    operation: config.operation === "generate" ? "generate" : "stream", count: messagesExchangeCount(config),
    async execute(invoke) {
      const capture = await runMessagesExchanges(config, request, body => invoke(body, captureMessages));
      return checkDirectMessagesExchanges(config, capture);
    },
  });
}

export async function recordOfficialResponses(root: string, selector: string | null, preflight: boolean, apiKey: string | undefined) {
  const completed = isCompletedResponsesSelector(selector) ? selector : undefined;
  if (!completed && selector !== responsesSelector) throw new AcquisitionError(`official Responses recording requires one exact --scenario (such as ${responsesSelector})`);
  const scenario = completed ? completedResponsesCase(completed) : { config: responsesConfig, count: 1 };
  const destination = () => {
    try {
      const dir = responsesDirectory(root, completed);
      const config = lstatSync(join(dir, "config.yaml"));
      if (!config.isFile() || config.size > responsesRequestLimit || !hasOnlyConfig(dir)) throw new Error("not a fresh regular config");
      const { dev, ino } = lstatSync(dir);
      return { dir, dev, ino, configDev: config.dev, configIno: config.ino };
    } catch {
      throw new AcquisitionError("official Responses recording requires one fresh config-only case directory using regular paths");
    }
  };
  const admitted = destination();
  const { dir } = admitted;
  const { configBytes, config } = readOfficialConfig(join(dir, "config.yaml"), preflight ? "" : apiKey ?? "");
  if (!isDeepStrictEqual(config, scenario.config)) throw new AcquisitionError("expected the approved Responses config");
  const version = officialClientPin("openai");
  verifyResponsesReferenceVersion(version);
  const request = completed ? completedResponsesRequest(completed, 0) : responsesRequest();
  assertPublicRecordingContent(request, [preflight ? "" : apiKey ?? ""]);
  const transport = responsesNativeTransport();
  if (preflight) {
    console.log(`Official Responses recording preflight passed: ${selector}; Node OpenAI ${version}; config sha256=${digest(configBytes)}; no request sent`);
    console.log(`Native transport configuration: ${transport}; egress policy and connectivity not verified by preflight`);
    if (completed) console.log(`Maximum ${scenario.count} POST(s), ${completedResponsesOutputBudget} output tokens per POST; no retries`);
    return;
  }
  if (!apiKey?.trim()) throw new AcquisitionError("OPENAI_API_KEY is absent or empty");
  await acquireOfficialCase({ tc: { dir, name: completed ?? responsesSelector, provider: openAIResponses.provider }, configBytes,
    protocol: completed ? openAICompletedResponses : openAIResponses, completedSelector: completed,
    model: scenario.config.model, apiKey, client: { name: responsesClient, version }, operation: "stream", count: scenario.count,
    execute: invoke => completed ? runCompletedResponses(completed, req => invoke(req, captureCompletedResponse))
      : invoke(request, captureIncompleteResponse),
    verifyDestination: () => {
      if (!isDeepStrictEqual(destination(), admitted)) throw new AcquisitionError("Responses recording destination changed during acquisition");
    },
  });
}

type OfficialDriver<T> = (input: { baseURL: string; token: string; request: Record<string, unknown> }, signal: AbortSignal) => Promise<T>;
type OfficialInvoke = <T extends { completed: boolean }>(request: Record<string, unknown>, driver: OfficialDriver<T>) => Promise<T>;

export async function acquireOfficialCase({ tc, configBytes, protocol, model, apiKey, client, operation, count, execute, verifyDestination, completedSelector }: {
  tc: TestCase; configBytes: Buffer; protocol: OfficialProtocol; model: string; apiKey: string;
  completedSelector?: CompletedResponsesSelector;
  client: { name: string; version: string }; operation: "stream" | "generate"; count: number;
  execute: (invoke: OfficialInvoke) => Promise<unknown>;
  verifyDestination?: () => void;
}) {
  if (!Number.isSafeInteger(count) || count < 1 || count > 4 || (operation === "generate" && count !== 1)) {
    throw new AcquisitionError("invalid official operation or exchange count");
  }
  const proxyToken = `recording-${randomUUID()}`;
  const secrets = [apiKey, proxyToken];
  assertPublicRecordingContent(parseConfig(configBytes.toString("utf8"), "official recording config"), secrets);
  assertPublicRecordingContent(configBytes.toString("utf8"), secrets);
  const configPath = join(tc.dir, "config.yaml");
  if (!lstatSync(configPath).isFile() || !readFileSync(configPath).equals(configBytes) || !hasOnlyConfig(tc.dir)) {
    throw new AcquisitionError("official recording requires a fresh unchanged config-only case");
  }
  const responses = new Map<number, Buffer>();
  const requests = new Map<number, RequestSnapshot>();
  const approved: Record<string, unknown>[] = [];
  const proxy = await startRecordingProxy({ provider: tc.provider, operation, target: protocol.origin,
    official: { protocol, apiKey, proxyToken, requests: approved, completedSelector },
    onResponse: (index, body) => { responses.set(index, body); },
    onRequest: (index, request) => { requests.set(index, request); },
  });
  const signal = AbortSignal.timeout(60_000);
  const capture = await execute(async (request, driver) => {
    if (approved.length >= count) throw new AcquisitionError("official SDK exceeded the declared exchange count");
    assertPublicRecordingContent(request, secrets);
    approved.push(request);
    const result = await driver({ baseURL: `http://127.0.0.1:${proxy.port}${protocol.sdkBasePath ?? "/v1/"}`, token: proxyToken, request }, signal)
      .catch(error => {
        if (protocol.name !== openAIResponses.name) throw error;
      });
    const status = proxy.providerStatus;
    if (status === 401 || status === 403) throw new AcquisitionError(`Provider rejected authentication or access (HTTP ${status})`);
    if (status === 429) throw new AcquisitionError("Provider rejected the request due to quota or rate limiting (HTTP 429)");
    if (status !== undefined && status !== 200) throw new AcquisitionError(`Provider rejected the request (HTTP ${status})`);
    if (proxy.errors.length) {
      const transport = proxy.errors.find(error => /^provider connection failed(?: \([A-Z0-9_]+\))?$/.test(error));
      throw new AcquisitionError(transport ?? "official capture failed proxy validation; no evidence published");
    }
    const response = responses.get(approved.length - 1);
    if (!result?.completed || status !== 200 || !response) {
      throw new AcquisitionError("official SDK did not complete a live native exchange");
    }
    assertPublicRecordingContent(response.toString("utf8"), secrets);
    assertPublicRecordingContent(operation === "generate" ? officialUnaryValue(response, protocol.terminal) : officialStreamValues(response, protocol.terminal), secrets);
    assertPublicRecordingContent(result, secrets);
    if (protocol.name === openAIResponses.name) {
      try {
        if (completedSelector) checkCompletedResponsesAcquisition(completedSelector, approved.length - 1, response, result);
        else checkResponsesAcquisition(response, result);
      } catch {
        throw new AcquisitionError("official Responses SDK and native stream failed semantic validation; no evidence published");
      }
    }
    return result;
  }).finally(async () => {
    try { await proxy.close(); }
    finally {
      if (protocol.name === anthropicMessages.name) {
        const status = proxy.providerStatus;
        console.log(`provider_http_status=${status !== undefined && status >= 100 && status <= 599 ? status : "unreported"}`);
      }
    }
  });
  if (proxy.requestCount !== count || responses.size !== count || requests.size !== count) {
    throw new AcquisitionError(`official ${protocol.name === openAIResponses.name ? "Responses" : "Chat"} capture did not complete exactly the declared native exchanges`);
  }
  const inputs = Array.from({ length: count }, (_, index) => {
    const input = responses.get(index);
    if (!input?.toString("utf8").trim() || !requests.get(index)) throw new AcquisitionError(`official ${protocol.name === openAIResponses.name ? "Responses" : "Chat"} native exchange was incomplete`);
    const name = operation === "generate" ? "input.response.json" : count > 1 ? `input-${index + 1}.sse` : "input.sse";
    return [name, input] as const;
  });
  const files = {
    ...Object.fromEntries(inputs),
    [acquisitionRequestFile]: Buffer.from(Array.from({ length: count }, (_, index) => JSON.stringify(requests.get(index))).join("\n") + "\n"),
    [acquisitionSDKFile]: Buffer.from(JSON.stringify(capture, null, 2) + "\n"),
  };
  const digests = Object.fromEntries(Object.entries({ "config.yaml": configBytes, ...files }).map(([name, value]) => [name, digest(value)]));
  const metadata = Buffer.from(JSON.stringify({ profile: protocol.name, source: "live", origin: protocol.origin,
    client, model, ...(protocol.requestHeaders ? { protocolHeaders: Object.fromEntries(Object.keys(protocol.requestHeaders).map(name =>
      [name, requests.get(0)?.headers[name]])) } : {}), inputs: digests }, null, 2) + "\n");
  const staged = { ...files, [acquisitionMetadataFile]: metadata };
  const limits = completedSelector ? completedResponsesFileLimits(completedSelector) : undefined;
  for (const [name, bytes] of Object.entries(staged)) {
    if (limits && (limits[name] === undefined || bytes.length > limits[name])) {
      throw new AcquisitionError(`completed Responses evidence exceeds its file limit: ${name}`);
    }
    assertPublicRecordingContent(bytes.toString("utf8"), secrets);
  }
  assertPublicRecordingContent([capture, [...requests.values()]], secrets);
  verifyDestination?.();
  if (!readFileSync(configPath).equals(configBytes)) throw new AcquisitionError("recording config changed during acquisition");
  commitRecording(tc.dir, stage => {
    for (const [name, bytes] of Object.entries(staged)) writeFileSync(join(stage, name), bytes);
  }, "acquisition");
  console.log(`Recorded ${count} completed ${protocol.name} exchange${count > 1 ? "s" : ""} and observed SDK and native request evidence`);
}

async function main() {
  const args = process.argv.slice(2);
  if (args[0] === "--") args.shift();
  const { values, tokens } = parseArgs({ args, tokens: true, options: {
    profile: { type: "string" }, scenario: { type: "string" }, preflight: { type: "boolean" },
  } });
  for (const name of ["profile", "scenario"]) {
    if (tokens.filter(token => token.kind === "option" && token.name === name).length > 1) {
      throw new AcquisitionError(`duplicate recording option: --${name}`);
    }
  }
  const envProfile = process.env.CONFORMANCE_PROFILE;
  if (values.profile !== undefined && envProfile !== undefined && values.profile !== envProfile) {
    throw new AcquisitionError("explicit recording profile differs from CONFORMANCE_PROFILE");
  }
  const scenarioFilter = values.scenario ?? null;
  if (values.profile === openAIResponses.name || envProfile === openAIResponses.name) {
    if (values.profile !== openAIResponses.name) throw new AcquisitionError("official Responses recording requires --profile openai-responses");
    try { await recordOfficialResponses(CONFORMANCE_ROOT, scenarioFilter, values.preflight === true, process.env.OPENAI_API_KEY); }
    catch (error) {
      console.error(error instanceof AcquisitionError ? error.message : "official Responses recording failed validation or setup; no evidence authorized");
      process.exitCode = 1;
    }
    return;
  }
  if (isResponsesSelector(scenarioFilter)) {
    throw new AcquisitionError("official Responses recording requires --profile openai-responses");
  }
  const profileRoot = officialProfileRoot(CONFORMANCE_ROOT);
  if (values.profile === undefined && envProfile === undefined && scenarioFilter !== null &&
      existsSync(join(profileRoot, "openai-compatible", "recorded"))) {
    const { discoverChatCases } = await import("./gateway-inbound-scenarios.mts");
    if (discoverChatCases(profileRoot).some(caseFile => caseFile.name === scenarioFilter)) {
      throw new AcquisitionError("official Chat recording requires --profile openai-chat");
    }
  }

  if (values.profile === anthropicMessages.name || envProfile === anthropicMessages.name) {
    if (values.profile !== anthropicMessages.name) throw new AcquisitionError("official Messages recording requires explicit --profile anthropic-messages");
    try { await recordOfficialMessages(scenarioFilter, values.preflight === true); }
    catch (error) {
      console.error(error instanceof AcquisitionError ? error.message : "official Messages recording failed validation or setup; no evidence authorized");
      process.exitCode = 1;
    }
    return;
  }
  if (values.profile === undefined && scenarioFilter !== null && /^anthropic\/recorded\/[a-z0-9][a-z0-9-]*$/.test(scenarioFilter) &&
      existsSync(join(profileRoot, scenarioFilter))) {
    throw new AcquisitionError("official Messages recording requires explicit --profile anthropic-messages");
  }
  if (officialProfile({ CONFORMANCE_PROFILE: values.profile ?? envProfile })) {
    try { await recordOfficialChat(scenarioFilter, values.preflight === true); }
    catch (error) {
      console.error(error instanceof AcquisitionError ? error.message : "official Chat recording failed validation or setup; no evidence authorized");
      process.exitCode = 1;
    }
    return;
  }

  if (values.preflight) throw new AcquisitionError("recording preflight requires --profile openai-chat");
  let cases = discoverRecordedCases();

  if (scenarioFilter) {
    cases = cases.filter((tc) => tc.name.includes(scenarioFilter));
    if (cases.length === 0) {
      console.error(`No recorded test cases matching: ${scenarioFilter}`);
      process.exit(1);
    }
  }

  if (cases.length === 0) {
    console.log("No recorded test cases found.");
    console.log("Create a config.yaml in a <provider>/recorded/<name>/ directory.");
    return;
  }

  const providers = new Set(cases.map((tc) => tc.provider));
  checkAPIKeys(providers);

  console.log(`Found ${cases.length} recorded test case(s)\n`);

  let errors = 0;
  for (const tc of cases) {
    console.log(`Recording: ${tc.name}`);
    try {
      await recordTestCase(tc);
    } catch (err) {
      console.error(`  ERROR: ${err}`);
      errors++;
    }
  }

  if (errors > 0) {
    console.error(`\n${errors} error(s) encountered.`);
    process.exit(1);
  }

  console.log("\nDone.");
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(resolve(process.argv[1])).href
) {
  main().catch((err) => {
    console.error(err);
    process.exit(1);
  });
}
