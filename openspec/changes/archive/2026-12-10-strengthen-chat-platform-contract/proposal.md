## Why

Successful native completion can masquerade as cancellation, and an unauthenticated path probe can return an error without reaching the router. The standalone Chat contract needs evidence that distinguishes both outcomes.

## What Changes

- Observe native response termination on both held and normally completed streams.
- Probe namespace route and method behavior with a delegated service account as well as without credentials.
- Keep the standalone contract and the independent recorded replay gate in place.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-openai-chat-completions-adapter`: Make the platform test evidence for caller cancellation and route rejection causally specific.

## Impact

Only the existing Go and TypeScript platform tests and this evidence requirement change. No public API, runtime, CI wiring, dependencies, or recordings change.
