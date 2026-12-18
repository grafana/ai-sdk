# Proposal

## Why

The OpenAI-compatible adapter sends structured tool results as JSON strings, even to servers that can consume native Chat content parts. Those servers need an explicit opt-in so a continued tool turn can deliver media instead of a textual representation of it.

## What Changes

- Add a model configuration option for native multipart tool results. Keep stringification as the default.
- Preserve ordered text and supported file parts and their extensions; reject unsupported parts before transport when opted in.
- Verify complete request bodies for both unary and streaming calls against the pinned compatible adapter.

## Capabilities

### New Capabilities

- `openai-compatible-multipart-tool-results`: Optional native Chat content arrays on tool messages.

### Modified Capabilities

- `openai-compatible-file-data-urls`: Scope existing user-file data URL normalization to user messages, separate from native tool results.

## Impact

Affects the standalone OpenAI-compatible provider and its request conformance coverage. Gateway configuration, user messages and response streams are unchanged.
