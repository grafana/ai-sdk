## Why

Bedrock cross-region IDs such as `us.openai.gpt-6-sol` resolve as non-reasoning models, so reasoning options are dropped. Closes #1376.

## What Changes

- Strip `global`, `us`, `eu`, `apac`, `us-gov`, `jp`, `au` and `ca` prefixes, together with `openai.`, when resolving capabilities.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Classify region-prefixed Bedrock OpenAI model IDs.

## Impact

Only capability resolution changes. The request keeps the original model ID.
