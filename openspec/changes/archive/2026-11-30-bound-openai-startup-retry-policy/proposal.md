## Why

OpenAI Responses can report a startup error with HTTP 200. Callers need to know whether it is a setup failure eligible for fallback or an error in an already-selected stream. The existing timing boundary is useful, but quota exhaustion should not be treated as a transient rate limit.

## What Changes

- Specify the existing Responses preflight boundary and the default fallback context-window veto.
- Treat exact streamed `insufficient_quota` as non-retryable while retaining its synthesized status and error evidence.
- Prove the behavior for two native candidates and request-only Gateway accounts.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: bounded startup and quota classification.
- `fallback-stream-error`: limits of the default context-window veto.

## Impact

No API shape, SDK retry budget, SSE framing, Gateway public error mapping, or buffered fallback changes. SDK orchestration stops retrying direct Responses setup on exact streamed quota exhaustion, and a Gateway account chain stops instead of moving to the next account.
