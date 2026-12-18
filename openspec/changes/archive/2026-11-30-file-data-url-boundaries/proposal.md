## Why

Data URLs are split independently in four places. Core can mistake a marker in the payload for a header token. OpenAI-compatible can emit percent-encoded bytes as if they were base64.

## What Changes

- Share raw data-URL structure parsing; keep acceptance and decoding at each caller.
- Keep percent data URLs on the user UI file URL arm. Decode them only when the compatible Chat wire shape requires inline data. Preserve image URLs verbatim there.
- Keep generated-file admission and byte limits and observability's no-fetch/skip rules.

## Non-goals

No new public API, MIME sniffing changes, media types, remote downloads of prompt files, or ProviderWire changes.

## Capabilities

### New Capabilities

- `openai-compatible-file-data-urls`: Native Chat request conversion for explicit data URLs.

### Modified Capabilities

- `ui-message-conversion`: User data-URL passthrough and the existing inline base64 branch.
- `provider-v4-content-model`: Specify existing generated data-URL decoding policy and limits.

## Impact

SDK core, OpenAI-compatible adapter, generated files and Agent Observability recording.
