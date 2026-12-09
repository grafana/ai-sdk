#!/usr/bin/env tsx

import { resolve } from "node:path";
import { anthropicMessages, officialProfile, officialProfileRoot } from "./official-profile.mts";
import { main as generateFixtures } from "./generate-fixtures.mts";

async function main() {
  if (!officialProfile()) return generateFixtures();

  const index = process.argv.indexOf("--scenario");
  const filter = index === -1 ? undefined : process.argv[index + 1];
  const { generateChatCases, generateMessagesCases } = await import("./gateway-generate-inbound.mts");
  const messages = process.env.CONFORMANCE_PROFILE === anthropicMessages.name;
  if (messages && process.env.ANTHROPIC_API_KEY) throw new Error("unset ANTHROPIC_API_KEY before generating Messages expectations");
  const generate = messages ? generateMessagesCases : generateChatCases;
  await generate(officialProfileRoot(resolve(import.meta.dirname, "..")), { scenario: filter ?? process.env.SCENARIO,
    check: process.argv.includes("--check") || process.env.CONFORMANCE_CHECK === "1" });
}

main().catch(error => { console.error(error); process.exitCode = 1; });
