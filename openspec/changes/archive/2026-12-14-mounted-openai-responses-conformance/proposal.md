## Why

The mounted OpenAI Responses API is not covered by codec-only comparisons or a synthetic upstream. We need an offline check through the authenticated public handler and the configured native OpenAI provider, observed by current official SDKs.

## What Changes

- Add explicitly selected Go and Node Responses rows for recorded text, a stateless tool continuation, and structured output.
- Compare independently observed direct and mounted SDK streams, native request bodies and credential roles, and refused public requests.
- Keep the existing default ProviderWire and recorded inbound inventories unchanged.

## Capabilities

### Modified Capabilities

- `conformance-testing`: opt-in recorded Responses proof through the public namespace route.

## Impact

Test tooling and evidence only. No new recording, live request, runtime route change, or support claim for unexecuted routes or terminal outcomes.
