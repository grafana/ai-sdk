## Why

Upstream `ai@7.1.5` retries a retryable provider error that arrives in the response stream before any output (vercel/ai#26099). Go retried only `DoStream` setup failures, so the same call ended with an error and no output (#1271).

## What Changes

- Retry a retryable pre-output `PartError` with the same model under `MaxRetries`, sharing one per-step budget with request retries.
- A negative `MaxRetries` now fails before any model call instead of being treated as 0.

## Non-goals

- Explicit `streamRetries` and `onError` retry requests (#209).
- Retrying after output.

## Capabilities

### Modified Capabilities

- `retry`: pre-output stream errors are retried; negative `MaxRetries` is rejected.

## Impact

`streamtext.go` and `retry.go`, and therefore `GenerateText` and agents.
