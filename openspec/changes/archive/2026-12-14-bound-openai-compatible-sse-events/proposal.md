# Proposal

## Why

The OpenAI-compatible decoder buffers a provider SSE event until a blank line. An event that grows without completing can consume Gateway memory even when HTTP request deadlines and stream idle limits are in place.

## What Changes

- Apply the upstream 64 × 1024 × 1024 UTF-16 code unit default to one OpenAI-compatible SSE event, including incomplete data and lines.
- Fail oversized events through the provider's existing stream error path without emitting partial or subsequent events. Do not limit the total stream size or event count.
- Parameterize the shared internal reader for other provider decoders without a public limit option or a new Gateway transport limit.

## Capabilities

### Modified Capabilities

- `openai-compatible-stream-termination`: define the per-event bound and terminal failure behavior.

## Impact

Shared SSE framing, the OpenAI-compatible provider, and focused HTTP and frontend integration coverage. Other decoders, public APIs, request snapshots, and recorded provider inputs are unchanged.
