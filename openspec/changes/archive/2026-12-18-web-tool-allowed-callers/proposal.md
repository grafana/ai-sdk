## Why
Anthropic web tools currently discard caller restrictions, leaving dynamic filtering enabled when callers explicitly request direct-only execution (#1213).

## What Changes
Validate and forward allowedCallers for all supported web search/fetch variants using their existing generated native fields.

## Capabilities
### Modified Capabilities
- `sdk-provider-tools`: Anthropic web caller restrictions.

## Impact
Anthropic request conversion and shared Vertex/Foundry paths. No public Go API or dependency changes.

## Non-goals
Local tool routing, Bedrock tools, streaming response changes, and privacy guarantees about provider execution.
