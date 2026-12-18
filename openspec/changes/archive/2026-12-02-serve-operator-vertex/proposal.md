## Why

An operator can switch a public alias between direct Anthropic and OpenAI
without changing the client. The same alias should be able to use Claude on
Vertex AI, with its configured Google account and the existing Gateway
authorization, routing and observability.

## What Changes

- Add named `type: vertex` instances to the startup operator catalog. Require
  explicit project, location and one authentication mode: service-account key
  from a secret environment variable or the deployment's Google ADC identity.
- Construct the Vertex Claude adapter on the Gateway's bounded transport with
  zero SDK retries. Use the existing alias, discovery, routing, attempt and
  response paths for ProviderWire, Messages and Chat Completions.
- Prove both auth modes and wire targets through the authenticated plugin with
  fake Google token and model endpoints. Document supported native settings
  and the difference between configured route and responding model.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-provider-configuration`: Vertex operator settings, startup
  validation, account ownership, transport and discovery.
- `gateway-native-provider-options`: Native Vertex option and ingress
  translation behavior, including account protections.

## Impact

Requires the refreshed Go Anthropic Vertex constructors. Does not change the
SDK, Cloud request BYOK, saved stack catalogs, Gateway client APIs, or ingress
protocols. Does not add Gemini, inventory, live health probes or capabilities
specific to direct Anthropic. Bedrock can land independently.
