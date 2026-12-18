# Proposal

## Why

A native Responses stream can report an error before a finish that describes why output was cut short. Clients of the mounted Responses route need an unambiguous terminal failure rather than a length-only completion that hides the error.

## What Changes

- Specify that a provider error part terminates the mounted Responses stream with the existing public failure mapping. A later provider finish does not replace that failure or supply usage.
- Keep native error evidence separate from the public error response and retain the length-only finish behavior for streams that did not emit an error.

## Capabilities

### Modified Capabilities

- `gateway-openai-responses-codec`: clarify precedence of provider error events over subsequent finish data.

## Impact

The mounted Responses route retains its existing event schema and status/category map. An accepted native `response.failed` error event takes precedence over its projected length finish, including when the native message is empty.
