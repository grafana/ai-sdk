#!/usr/bin/env tsx

import { resolve } from "node:path";
import { main as generateFixtures } from "./generate-fixtures.mts";
import { anthropicMessages, isResponsesSelector, officialProfile, officialProfileRoot, openAIResponses } from "./official-profile.mts";

async function main() {
  const args = [process.env.SCENARIO, ...process.argv.slice(2).map(arg => arg.replace(/^--(?:profile|scenario)=/, ""))];
  if (process.env.CONFORMANCE_PROFILE === openAIResponses.name || args.includes(openAIResponses.name) || args.some(isResponsesSelector)) {
    throw new Error("Responses does not generate expectations; use replay:responses to check its acquisition");
  }
  if (!officialProfile()) return generateFixtures();

  const index = process.argv.indexOf("--scenario");
  const scenario = index === -1 ? process.env.SCENARIO : process.argv[index + 1];
  if (index !== -1 && !scenario) throw new Error("--scenario requires an exact case name");
  const { generateChatCases, generateMessagesCases } = await import("./gateway-generate-inbound.mts");
  const messages = process.env.CONFORMANCE_PROFILE === anthropicMessages.name;
  if (messages && process.env.ANTHROPIC_API_KEY) throw new Error("unset ANTHROPIC_API_KEY before generating Messages expectations");
  const generate = messages ? generateMessagesCases : generateChatCases;
  await generate(officialProfileRoot(resolve(import.meta.dirname, "..")), {
    scenario, check: process.argv.includes("--check") || process.env.CONFORMANCE_CHECK === "1",
  });
}

main().catch(error => { console.error(error); process.exitCode = 1; });
