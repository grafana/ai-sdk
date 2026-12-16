# Proposal

## Why

The native Responses route must keep reporting a clean upstream cutoff as `upstream_error` after providers start reporting `interrupted` instead of closing without a finish.

## What Changes

- Accept an otherwise valid interrupted finish for failure projection, including when text, reasoning or tool-input blocks remain open.
- Preserve validation and response inspection. Malformed finishes still fail as invalid output, and an inspection denial still takes precedence.

## Capabilities

### Modified Capabilities

- `gateway-execution-runtime`: Apply interruption-aware validation consistently to the native Responses route and existing native routes.
- `gateway-openai-responses-codec`: Preserve the upstream failure envelope on interruption without emitting completion or incomplete-success events.

## Impact

Both mounted Responses routes share the same codec. Neither request handling nor the ProviderWire response changes.
