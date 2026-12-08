#!/usr/bin/env tsx

import { existsSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { createAnthropic } from "@ai-sdk/anthropic";
import { createOpenAI } from "@ai-sdk/openai";
import { createAmazonBedrock } from "@ai-sdk/amazon-bedrock";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import { generateAnthropicStreamParts } from "./anthropic-stream-parts.mts";
import { generateAnthropicUnary } from "./anthropic-unary.mts";
import { generateOpenAICompatibleToolArguments } from "./openai-compatible-tool-arguments.mts";
import { generateAnthropicPromptConversion } from "./anthropic-prompt-conversion.mts";
import { loadConfig, writeRequestSnapshots, type TestCase } from "./common.mts";
import { discoverCases } from "./gateway-matrix.mts";
import { formatProviderParts, PROVIDER_PARTS_FILE } from "./provider-parts.mts";
import { replayRequestErrors, startReplay } from "./replay.mts";
import { executeScenario } from "./scenario.mts";

const CONFORMANCE_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");

export function createModel(providerName: string, modelID: string, baseURL: string) {
  switch (providerName) {
    case "anthropic":
      return createAnthropic({ baseURL: `${baseURL}/v1`, apiKey: "test-api-key" })(modelID);
    case "openai":
      return createOpenAI({ baseURL: `${baseURL}/v1`, apiKey: "test-api-key" }).responses(modelID);
    case "bedrock":
      return createAmazonBedrock({ baseURL, apiKey: "test-api-key", region: "us-east-1" })(modelID);
    case "openai-compatible":
      return createOpenAICompatible({ name: "openai-compatible", baseURL: `${baseURL}/v1`, apiKey: "test-api-key", includeUsage: true, supportsStructuredOutputs: true })(modelID);
    default:
      throw new Error(`Unknown provider: ${providerName}`);
  }
}

async function generateExpected(tc: TestCase) {
  const cfg = loadConfig(tc.dir);
  if (cfg.operation === "generate" && !existsSync(join(tc.dir, "input.response.json"))) {
    throw new Error(`unary replay input is required: ${join(tc.dir, "input.response.json")}`);
  }
  const replay = await startReplay(tc);
  try {
    const result = await executeScenario(tc, createModel(tc.provider, cfg.model, replay.url));
    await replay.close();
    const replayErrors = [...replayRequestErrors(replay), ...replay.stray];
    if (replayErrors.length) throw new Error(replayErrors.join("\n"));
    if (Boolean(result.error) !== Boolean(cfg.expectStreamError)) throw new Error(result.error ?? "expected a stream error");
    if (cfg.expectOutputValidationError && (result.outputFailure !== "schema-validation" || result.object !== null)) {
      throw new Error("expected structured output schema rejection");
    }
    if (cfg.assertOutputValue && (result.object == null || result.outputError !== undefined)) {
      throw new Error(`assertOutputValue requires non-null parsed output: ${result.outputError ?? "none produced"}`);
    }
    if (cfg.operation === "generate") {
      if (replay.requests.length !== 1) throw new Error(`expected one unary request, got ${replay.requests.length}`);
      writeFileSync(join(tc.dir, "expected-generate.json"), JSON.stringify(result.generate, null, 2) + "\n");
    } else {
      writeFileSync(join(tc.dir, "expected.jsonl"), result.chunks.map(chunk => JSON.stringify(chunk)).join("\n") + "\n");
      if (result.providerParts) writeFileSync(join(tc.dir, PROVIDER_PARTS_FILE), formatProviderParts(result.providerParts));
      if (existsSync(join(tc.dir, "expected-usage.json"))) writeFileSync(join(tc.dir, "expected-usage.json"), JSON.stringify(result.usage, null, 2) + "\n");
      const objectPath = join(tc.dir, "expected-object.json");
      if (cfg.expectOutputValidationError) {
        rmSync(objectPath, { force: true });
        console.log("  no parsed output golden; Go asserts schema rejection");
      } else if (result.outputError !== undefined) {
        rmSync(objectPath, { force: true });
        console.log(`  output validation failed: ${result.outputError}`);
      } else if (cfg.responseFormat) writeFileSync(objectPath, JSON.stringify(result.object, null, 2) + "\n");
    }
    writeRequestSnapshots(join(tc.dir, "expected-requests.jsonl"), replay.requests.map(({ method, path, headers, body }) => ({ method, path, headers, body })));
    console.log(`  OK: ${result.chunks.length} chunks, ${replay.requests.length} request(s)`);
  } finally {
    await replay.close();
  }
}

async function main() {
  const index = process.argv.indexOf("--scenario");
  const filter = index === -1 ? undefined : process.argv[index + 1];
  const matchesFilter = (generator: string) => !filter || generator.includes(filter);
  const includeStreamParts = matchesFilter("anthropic-stream-parts");
  const includeUnary = matchesFilter("anthropic-unary");
  const includePromptConversion = matchesFilter("anthropic-prompt-conversion");
  const includeCompatibleToolArguments = matchesFilter("openai-compatible-tool-arguments");
  const cases = discoverCases(CONFORMANCE_ROOT).filter(tc => !filter || tc.name.includes(filter));
  if (!cases.length && !includeStreamParts && !includeUnary && !includePromptConversion && !includeCompatibleToolArguments) throw new Error("No test cases found");
  let errors = 0;
  for (const tc of cases) {
    console.log(`Generating: ${tc.name}`);
    try { await generateExpected(tc); }
    catch (error) { console.error(error); errors++; }
  }
  try {
    if (includeStreamParts) await generateAnthropicStreamParts();
    if (includeUnary) await generateAnthropicUnary();
    if (includePromptConversion) await generateAnthropicPromptConversion();
    if (includeCompatibleToolArguments) await generateOpenAICompatibleToolArguments();
  } catch (error) {
    console.error(error);
    errors++;
  }
  if (errors) throw new Error(`${errors} error(s) encountered`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch(error => { console.error(error); process.exitCode = 1; });
}
