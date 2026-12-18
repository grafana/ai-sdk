# Proposal

## Why

Cloud callers can bring Anthropic and OpenAI accounts for one Gateway request, but cannot run Claude on Vertex with their own Google service account. Extend the existing request-only route without letting tenant input select a different identity or OAuth destination.

## What Changes

- Accept `vertex/anthropic/<model>` and ordered `providerOptions.gateway.byok.vertex` accounts with `project`, `location`, and `googleCredentials: { clientEmail, privateKey }` on the existing Cloud ProviderWire route. Reuse the current request-routing controls and attempt bound.
- Validate all supplied accounts locally before execution. Construct a service-account key document from the accepted fields and pin Google OAuth and Vertex inference to their built-in endpoints. Use only the selected request's accounts, never deployment identity, a stored account, or a shared token source.
- Let a positively identified account-specific OAuth rejection advance the existing fallback chain before inference. Keep cancellation, local refusal, ordinary inference errors and stream commitment distinct. Publish only observed attempts and keep OAuth secrets out of diagnostics and capture.
- Add typed Go client fields for the same wire shape; retain existing direct-account JSON, opaque options/results and caller-owned request metadata.

## Non-goals

No operator authentication or catalog changes, saved credentials, BYOK discovery, Gemini, new ingress, or extra direct-Anthropic capabilities. No new retry owner, Gateway controls or provider deadlines exposed to callers.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-request-byok`: admit Vertex request accounts, with provider-specific credential validation, fixed destinations, request lifetimes and a bounded token-failure disposition.
- `grafana-gateway-client`: emit the typed Vertex account shape through the existing `GatewayOptions` API.

## Impact

The authenticated selector, BYOK decoder and candidate factory, logical observation, independent Go client, and ProviderWire command tests are affected. The implementation depends on the verified operator Vertex candidate and its explicit-key SDK path. This change does not implement or modify that prerequisite.
