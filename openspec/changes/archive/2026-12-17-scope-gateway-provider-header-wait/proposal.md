# Proposal

## Why

Unary inference can fail with HTTP 504 after 10 seconds even when generation would complete within the Gateway's inference budget. Many providers send unary response headers only once generation is complete.

## What Changes

- Bound unary inference by the existing request deadline rather than a separate response-header timeout.
- Keep the per-attempt 10-second response-header timeout for streaming inference. Leave discovery and health probes, response size limits, and redirect handling unchanged.

## Capabilities

### Modified Capabilities

- `gateway-resource-policy`: Distinguish unary and streaming response-header limits.
- `gateway-provider-configuration`: Align OpenAI and OpenAI-compatible client bounds with the shared transport policy.

## Impact

Applies to Gateway inference across configured and BYOK providers. No change to client or provider wire formats, settings, or dependencies.
