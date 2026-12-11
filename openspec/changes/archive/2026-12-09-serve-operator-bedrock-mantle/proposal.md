## Why

A public model may be hosted by OpenAI directly or by Amazon Bedrock Mantle. The Gateway needs operator-defined Mantle instances to keep public model IDs stable while selecting the configured region and backend for each model.

## What Changes

- Allow named, listed-only `bedrock-mantle` providers in the operator catalog. Each instance takes an explicit AWS region and uses the deployment's workload credentials with SigV4.
- Allow Mantle primaries and fallbacks, with `bedrock-mantle` routing and discovery and `bedrock-mantle.responses` attempt attribution.
- Use the existing Responses adapter behind ProviderWire V4, the OpenAI Chat Completions subset, and the Anthropic Messages subset. Do not add an inbound Responses API or a Mantle Chat backend.
- Keep Mantle out of request BYOK, saved stack catalogs and unlisted selection.

## Capabilities

### Modified Capabilities

- `gateway-provider-configuration`: add regional operator Mantle instances and their access, routing and execution contracts.
- `gateway-request-routing`: distinguish the Mantle routing slug from its execution identity.

## Impact

Gateway startup and native model construction, the Mantle provider's regional endpoint helper, operator documentation, and offline plugin host verification.
