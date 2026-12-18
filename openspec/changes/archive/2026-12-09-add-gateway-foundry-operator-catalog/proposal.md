## Why

Operators with Claude deployments on Microsoft Foundry cannot currently serve them through the Gateway. Changing where Claude runs should not require callers to change the public model ID.

## What Changes

- Accept named, API-key-authenticated Foundry instances and explicit Claude deployment targets in the operator catalog.
- Serve listed targets through ProviderWire V4, Anthropic Messages, and OpenAI Chat Completions using the existing configured route and fallback rules.
- Keep request BYOK, saved stack catalogs, Entra identity, and non-Claude Foundry models out of scope.

## Capabilities

### Modified Capabilities

- `gateway-provider-configuration`: Configure, discover, and invoke listed Foundry targets with operator-owned credentials.

## Impact

Operator catalog parsing, configured model construction, and Gateway documentation and tests. This enables the Foundry adoption phase of the Assistant-aligned Gateway rollout without changing deployment configuration here.
