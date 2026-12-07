#!/usr/bin/env tsx

import {
  createServer,
  request as httpRequest,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import { request as httpsRequest } from "node:https";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { createAnthropic } from "@ai-sdk/anthropic";
import { createOpenAI } from "@ai-sdk/openai";
import { createAmazonBedrock } from "@ai-sdk/amazon-bedrock";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import { convertToModelMessages, streamText, stepCountIs } from "ai";
import { captureBedrockFixture } from "./bedrock-framing.mts";
import {
  type RequestSnapshot,
  type TestCase,
  buildMessages,
  buildOutput,
  buildStreamTextOptions,
  buildTools,
  createSourceIdNormalizer,
  loadConfig,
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

const PROVIDER_BASE_URLS: Record<string, string> = {
  anthropic: "https://api.anthropic.com",
  openai: "https://api.openai.com",
  "openai-compatible": process.env.OPENAI_COMPATIBLE_BASE_URL ?? "https://api.openai.com",
  // Bedrock uses a different recording path (custom fetch wrapper) because
  // SigV4 signing depends on the exact URL hostname. The proxy approach
  // breaks signing; see startBedrockFetchCapture below.
};

// --- Recording Proxy ---

async function startRecordingProxy(
  providerName: string,
  targetBase: string,
  onResponse: (index: number, body: Buffer) => void,
  onRequest: (index: number, request: RequestSnapshot) => void,
): Promise<{ port: number; close: () => Promise<void> }> {
  let callIndex = 0;
  const targetURL = new URL(targetBase);

  const server = createServer(
    (clientReq: IncomingMessage, clientRes: ServerResponse) => {
      const currentIndex = callIndex++;
      const requestChunks: Buffer[] = [];

      clientReq.on("data", (chunk: Buffer) => requestChunks.push(chunk));
      clientReq.on("end", () => {
        const requestBody = Buffer.concat(requestChunks);

        try {
          onRequest(
            currentIndex,
            normalizeRequestSnapshot(providerName, clientReq, requestBody.toString("utf8")),
          );
        } catch (err) {
          clientRes.writeHead(400);
          clientRes.end(`Invalid request snapshot: ${err}`);
          return;
        }

        const isHttps = targetURL.protocol === "https:";
        const reqFn = isHttps ? httpsRequest : httpRequest;

        const headers = { ...clientReq.headers };
        delete headers.host;
        delete headers["accept-encoding"];
        headers.host = targetURL.host;

        const proxyReq = reqFn(
          {
            hostname: targetURL.hostname,
            port: targetURL.port || (isHttps ? 443 : 80),
            path: clientReq.url ?? "",
            method: clientReq.method,
            headers,
          },
          (proxyRes) => {
            const responseChunks: Buffer[] = [];

            clientRes.writeHead(
              proxyRes.statusCode ?? 200,
              proxyRes.headers
            );

            proxyRes.on("data", (chunk: Buffer) => responseChunks.push(chunk));
            proxyRes.on("error", () => clientRes.destroy());
            clientRes.on("close", () => {
              if (!clientRes.writableFinished) proxyRes.destroy();
            });
            proxyRes.on("end", () => {
              const mediaType = proxyRes.headers["content-type"]?.split(";")[0].trim().toLowerCase();
              const encoding = proxyRes.headers["content-encoding"]?.toLowerCase();
              if (
                proxyRes.complete && proxyRes.statusCode === 200 && mediaType === "text/event-stream" &&
                (encoding === undefined || encoding === "identity")
              ) {
                onResponse(currentIndex, Buffer.concat(responseChunks));
              }
            });
            proxyRes.pipe(clientRes);
          }
        );

        proxyReq.on("error", (err) => {
          console.error(`  Proxy error: ${err.message}`);
          if (clientRes.headersSent) {
            clientRes.destroy();
          } else {
            clientRes.writeHead(502);
            clientRes.end("Proxy error");
          }
        });

        proxyReq.write(requestBody);
        proxyReq.end();
      });
    }
  );

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address() as { port: number };
      resolve({
        port: addr.port,
        close: () => new Promise<void>((r) => server.close(() => r())),
      });
    });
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

export function commitRecording(dir: string, writeStagedFiles: (stageDir: string) => void): void {
  const stageDir = mkdtempSync(join(dir, ".recording-"));
  const backupDir = join(stageDir, "backup");
  const isManaged = (name: string) => /^input(?:-\d+)?\.(?:chunks\.txt|sse)$/.test(name) ||
    name === "expected.jsonl" || name === "expected-requests.jsonl";
  let removeStage = true;

  try {
    writeStagedFiles(stageDir);
    const staged = readdirSync(stageDir, { withFileTypes: true });
    const names = staged.map(entry => entry.name);
    const stagedNames = names.filter(isManaged);
    const stagedInputs = names.filter(isStreamingInput);
    const suffix = stagedInputs.some(name => name.endsWith(".sse")) ? ".sse" : ".chunks.txt";
    const completeInputs = (stagedInputs.length === 1 && stagedInputs[0] === "input" + suffix) ||
      stagedInputs.every((_, i) => stagedInputs.includes(`input-${i + 1}${suffix}`));
    if (
      !stagedNames.includes("expected.jsonl") ||
      !stagedNames.includes("expected-requests.jsonl") ||
      names.includes("input.response.json") || stagedInputs.length === 0 || !completeInputs ||
      staged.some(entry => isManaged(entry.name) && !entry.isFile())
    ) {
      throw new Error("recording did not stage a complete fixture set");
    }

    const destination = readdirSync(dir, { withFileTypes: true });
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
      rmSync(stageDir, { force: true, recursive: true });
    }
  }
}

export async function recordTestCase(tc: TestCase, targetBase = PROVIDER_BASE_URLS[tc.provider]): Promise<void> {
  const resolved = resolveRecordingPlaceholders(loadConfig(tc.dir));
  const cfg = {
    ...resolved.value,
    maxRetries: resolved.value.maxRetries ?? 0,
  };

  if (cfg.operation === "generate") {
    throw new Error("recording operation: generate is not supported");
  }
  if (!cfg.prompt && !cfg.messages && !cfg.uiMessages) {
    console.error(`  SKIP: no prompt or messages in config (required for recording)`);
    return;
  }

  const fixtures = new Map<number, string | Buffer>();
  const requestSnapshots: Map<number, RequestSnapshot> = new Map();

  let port = 0;
  let close: () => Promise<void> = async () => {};
  let waitForCaptures: () => Promise<void> = async () => {};
  let bedrockFetch: typeof fetch | undefined;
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
    if (!targetBase) throw new Error(`No base URL for provider: ${tc.provider}`);
    const proxy = await startRecordingProxy(
      tc.provider,
      targetBase,
      (index, body) => {
        fixtures.set(index, body);
      },
      (index, request) => {
        requestSnapshots.set(
          index,
          normalizeRecordingSnapshot(request, resolved.replacements),
        );
      }
    );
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
          apiKey: process.env.OPENAI_COMPATIBLE_API_KEY ?? process.env.OPENAI_API_KEY ?? "",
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
    if (fixtures.size !== requestSnapshots.size) {
      throw new Error(
        `Captured ${fixtures.size} response(s) for ${requestSnapshots.size} request(s)`,
      );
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
      if (!process.env.OPENAI_COMPATIBLE_API_KEY && !process.env.OPENAI_API_KEY) {
        missing.push("OPENAI_COMPATIBLE_API_KEY or OPENAI_API_KEY (for openai-compatible)");
      }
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

async function main() {
  const scenarioIdx = process.argv.indexOf("--scenario");
  const scenarioFilter =
    scenarioIdx !== -1 ? process.argv[scenarioIdx + 1] : null;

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
