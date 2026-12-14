import { readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { createOpenAI } from "@ai-sdk/openai";
import type { LanguageModelV4CallOptions } from "@ai-sdk/provider";
import { parse } from "yaml";

export async function generateOpenAITextFormats(): Promise<void> {
  const root = resolve(import.meta.dirname, "../testdata/openai-text-formats");
  const require = createRequire(import.meta.url);
  const installed = require("@ai-sdk/openai/package.json").version;
  const baseline = parse(readFileSync(resolve(import.meta.dirname, "../upstream.yaml"), "utf8"));
  if (installed !== baseline.packages["@ai-sdk/openai"]) throw new Error("OpenAI package baseline mismatch");
  const cases: Array<{ name: string; model: string; options: LanguageModelV4CallOptions }> = JSON.parse(readFileSync(resolve(root, "cases.json"), "utf8"));
  const results = [];
  for (const tc of cases) {
    let request: Record<string, unknown> | undefined;
    const model = createOpenAI({ apiKey: "synthetic", fetch: async (_url, init) => {
      const body = JSON.parse(init!.body as string);
      request = Object.fromEntries(["input", "text", "prompt_cache_options", "temperature", "top_p"].filter(key => key in body).map(key => [key, body[key]]));
      return new Response(JSON.stringify({ id: "resp_current", created_at: 0, model: tc.model, output: [], status: "completed", usage: { input_tokens: 1, output_tokens: 0, total_tokens: 1 }, prompt_cache_diagnostics: { type: "cache_miss", reason: null, cache_missed_tokens: 0, comparison_reusable_tokens: 12, ignored: true } }), { headers: { "content-type": "application/json" } });
    } }).responses(tc.model);
    try {
      const result = await model.doGenerate(tc.options);
      results.push({ name: tc.name, request, metadata: result.providerMetadata });
    } catch (error) {
      if (request) throw error;
      results.push({ name: tc.name, rejected: true });
    }
  }
  writeFileSync(resolve(root, "expected.json"), JSON.stringify(results, null, 2) + "\n");
  console.log(`Generated ${results.length} synthetic cases against @ai-sdk/openai@${installed}`);
}
