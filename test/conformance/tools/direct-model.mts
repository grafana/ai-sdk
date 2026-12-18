import { createAmazonBedrock } from "@ai-sdk/amazon-bedrock";
import { createAnthropic } from "@ai-sdk/anthropic";
import { createOpenAI } from "@ai-sdk/openai";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";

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
