import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

const commit = '71aa4dd03a840c9a98bc7426402a96fb9fe147c2';
const repository = process.argv[2];
if (!repository) throw new Error('Usage: node --experimental-strip-types generate.mjs /path/to/vercel-ai');
const directory = mkdtempSync(join(tmpdir(), 'openai-catalog-'));
try {
  const source = execFileSync('git', ['-C', repository, 'show', `${commit}:packages/openai/src/openai-model-catalog.ts`]);
  const path = join(directory, 'catalog.ts');
  writeFileSync(path, source);
  const { openaiModelDefinitions, getOpenAILanguageModelEntry } = await import(pathToFileURL(path));
  const ids = new Set(Object.keys(openaiModelDefinitions));
  for (const id of [...ids]) ids.add(`${id}-2099-01-01`);
  for (const id of ['gpt-5.99', 'gpt-5.99-chat-latest', 'gpt-99', 'gpt-99-nano', 'o99', 'gpt-99-chat-latest', 'gpt-4-future', 'gpt-6-sol-fast', 'o4', 'o0', 'gpt-5.0', 'ft:gpt-99:org:custom:abc', 'acme-gpt-99-proxy', 'custom-model', 'gpt-6chat']) ids.add(id);
  const models = [...ids].sort().map(id => {
    const entry = getOpenAILanguageModelEntry(id);
    const c = entry.capabilities.language;
    return { id, isReasoningModel: c.reasoning.support === true, systemMessageMode: entry.requestConfig.language.systemMessageMode,
      supportsFlexProcessing: c.serviceTiers.flex, supportsPriorityProcessing: c.serviceTiers.priority,
      supportsNonReasoningParameters: c.reasoning.sampling === 'reasoning-effort-none',
      logprobsRequireNonReasoning: c.endpoints.responses.logprobsRequireNonReasoning,
      supportsConfigurationUpdate: c.configurationUpdates, supportsAsyncToolCalling: c.tools.async,
      supportsPromptCacheRetention: c.promptCache.retention, supportedReasoningEfforts: c.reasoning.efforts ?? null };
  });
  const responsesModelIDs = Object.entries(openaiModelDefinitions).filter(([, row]) => row.endpoints.includes('responses')).map(([id]) => id).sort();
  const fixture = `{\n  "upstreamCommit": "${commit}",\n  "package": "@ai-sdk/openai@4.0.125",\n  "responsesModelIDs": ${JSON.stringify(responsesModelIDs)},\n  "models": [\n${models.map(row => `    ${JSON.stringify(row)}`).join(',\n')}\n  ]\n}\n`;
  writeFileSync(new URL('./capabilities.json', import.meta.url), fixture);
} finally {
  rmSync(directory, { recursive: true, force: true });
}
