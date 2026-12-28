## ADDED Requirements

### Requirement: Region-prefixed Bedrock model IDs resolve like openai-prefixed IDs

The provider SHALL resolve capabilities for a model ID with a `global.`, `us.`, `eu.`, `apac.`, `us-gov.`, `jp.`, `au.` or `ca.` prefix before `openai.` as it does for the `openai.` ID, and SHALL send the original model ID.

#### Scenario: Cross-region reasoning model

- **WHEN** `reasoningEffort` is set for `global.openai.gpt-5.6-sol`
- **THEN** the request SHALL carry the effort and the original model ID without a non-reasoning warning
