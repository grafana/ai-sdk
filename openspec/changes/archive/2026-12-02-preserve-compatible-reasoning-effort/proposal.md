# Proposal

## Why

OpenAI-compatible endpoints distinguish an explicit null effort from an omitted field. Issue #743 identifies missing null and raw fallback behavior against registered `@ai-sdk/openai-compatible@3.0.96`.

## What Changes

- Preserve explicit JSON null and empty-string effort values.
- Add an explicit-null flag while retaining the existing Go string field.
- Forward raw `reasoning_effort` only when neither provider effort nor top-level reasoning is set.
- Preserve protection and warnings for other protected request fields.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openai-compatible-request-transform`: effort presence, null and raw fallback precedence.

## Impact

Only the OpenAI-compatible provider options, request conversion, tests and owning spec change. No dependencies or stream protocol changes. Raw verbosity and reasoning mapping are non-goals.
