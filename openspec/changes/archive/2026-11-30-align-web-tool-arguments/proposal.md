## Why

Malformed OpenAI web-search options can be silently dropped or coerced. Anthropic's web-tool validation and projection read the same arguments independently, so the two paths can disagree.

## What Changes

- Decode known Anthropic web search/fetch and OpenAI web search/preview options into small family-specific shapes before projection.
- Reject invalid known OpenAI web options before HTTP, as the registered TypeScript provider does. Preserve empty filters, explicit false, and unknown-field stripping.
- Preserve Anthropic's supported versions, warnings, and finite numeric range, including fractional limits. Do not change tool-choice filtering or unrelated tool families.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: specify validation and presence rules for hosted web-search arguments.
- `server-tools`: specify projection of zero, empty arrays, explicit false, and nested extensions.

## Impact

Malformed known OpenAI web arguments that used to be ignored can now fail generate or stream before transmission. Omit an optional key rather than setting it to null. No public Go API changes.
