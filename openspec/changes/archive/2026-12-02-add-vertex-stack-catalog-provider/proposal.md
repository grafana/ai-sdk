# Proposal

## Why

Stack writers can save direct Anthropic and OpenAI accounts, but cannot route a saved Claude model through a stack-owned Vertex AI account. Add Vertex to saved catalogs without sharing the operator's identity, deployment identity, or credentials from another catalog.

## What Changes

- Let writers configure a named `vertex` provider with public `project` and `location` and one write-only service-account credential under the existing provider-name secure key.
- Validate new inline credentials locally at admission. Keep ordinary retain, rotate, remove and delete semantics. Require a replacement credential when a provider changes type into or out of Vertex.
- Resolve the saved account on each authorized catalog request. Reuse the Vertex Claude inference adapter and Gateway routing; never consult operator or request accounts for saved credentials.
- Apply the existing blocklist to both the exact spelling and the Vertex-resolved ID on the same provider instance. Do not broaden the comparison for other providers.
- Keep configured discovery working. Vertex has no inventory adapter in this change: health and available-models report the existing not-checked outcome, with no Vertex probe.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-model-catalog-kind`: Add Vertex fields, secure-input validation, type-change rules and Vertex-specific blocklist matching.
- `gateway-stack-catalog-runtime`: Serve saved Vertex candidates with call-scoped authorization and existing routing and error boundaries.
- `gateway-configured-discovery`: Include configured Vertex routes without probing Vertex inventory or making it a condition of invocation.

## Impact

Additive `v1alpha1` schema and regenerated artifacts, admission and request-time selection in the Gateway plugin, and deterministic tests through the built plugin and Grafana. No new routes, roles, client protocol, operator configuration, request BYOK, UI, model inventory API, or health probe. Existing catalogs do not migrate.
