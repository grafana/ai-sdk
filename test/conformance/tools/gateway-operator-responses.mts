import { loadConfig, type TestCase } from "./common.mts";
import { createModel } from "./direct-model.mts";
import { replayRequestErrors, startReplay } from "./replay.mts";
import { executeScenario } from "./scenario.mts";

export const operatorResponsesExpectation = "gateway-operator-responses";

export function usesOperatorResponsesExpectation(provider: string): boolean {
  return provider === "openai" || provider === "bedrock-mantle";
}

export async function operatorResponsesBodies(tc: TestCase, signal: AbortSignal): Promise<string[]> {
  const cfg = loadConfig(tc.dir);
  const reference = { ...tc, provider: "openai" };
  const openai = cfg.providerOptions?.openai;
  if (openai?.store === true) {
    throw new Error(`${tc.name}: operator Responses replay cannot request storage`);
  }
  cfg.providerOptions = { ...cfg.providerOptions, openai: { ...openai, store: false } };
  const replay = await startReplay(reference);
  try {
    const result = await executeScenario(reference, createModel("openai", cfg.model, replay.url), signal, cfg);
    await replay.close();
    const errors = [...replayRequestErrors(replay), ...replay.stray];
    if (errors.length) throw new Error(errors.join("\n"));
    if (Boolean(result.error) !== Boolean(cfg.expectStreamError)) throw new Error(result.error ?? "expected a stream error");
    return replay.requests.map(request => request.bodyJSON);
  } finally {
    await replay.close();
  }
}
