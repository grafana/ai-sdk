## Why

A stack that brings its own Anthropic key can list models in a `ModelCatalog`, but cannot opt those candidates into container skills or Anthropic server-side fallback. Both features already have a deny-by-default policy in the operator catalog.

## What Changes

- Add the optional `skills` and `serverFallbacks` policies to listed primaries and fallbacks. Reuse the operator shape and per-attempt checks with the candidate's saved stack key.
- Reject a blocklisted explicit server-fallback model, or `allowDefault: true` with a non-empty blocklist on the same provider instance. Check at save and on every use without echoing policy values.
- Keep unlisted candidates policy-free. Leave operator catalogs, BYOK, discovery output, and endpoint approval unchanged.
- Configure policies through the API. Keep saved policies through catalog-page edits without letting a hidden grant move to another destination. Document the policies in the README catalog section and the catalog guide.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-model-catalog-kind`: Store and validate both optional candidate policies.
- `gateway-stack-catalog-runtime`: Enforce the stored policies per listed candidate using its saved key.
- `gateway-anthropic-skills`: Extend the existing skills policy to listed stack candidates.
- `gateway-anthropic-server-fallbacks`: Extend the existing server-fallback policy to listed stack candidates.
- `gateway-catalog-management`: Preserve API-set policies on page saves.

## Impact

ModelCatalog CUE and generated kinds; stack-catalog parse and candidate construction; catalog page save coverage and retargeting guard; catalog documentation. No provider adapter or client wire changes.
