## Why

Stack admins can invoke explicitly configured Bedrock routes using a saved account, but cannot yet connect or rotate it in the catalog UI, browse the account's models and inference profiles, or opt in to qualified selection. Inventory should help writers find a target without becoming a prerequisite for invocation or a claim of inference access.

## What Changes

- Add a saved Bedrock connection and whole-credential rotation flow under the existing catalog permissions. Writes and admission do not contact AWS. Bedrock accounts start in listed-only mode.
- Use bounded, signed AWS foundation-model and inference-profile lists for the existing saved-provider picker action, explicit health check and opted-in catalog discovery. Preserve partial evidence, distinguish absence from unknown, and never run inference as a check.
- Allow qualified selectors and blocklists on opted-in saved Bedrock instances. Canonical IDs and aliases win lookup; blocklist conflicts with listed targets are refused at admission and preflight, including equivalent Bedrock ID/ARN spellings. Invocation preserves the exact configured/requested target and does not consult inventory.
- Keep roles, routes, 3a secure storage and inference transport, and unrelated providers' behavior. No operator-wide unlisted selectors, request BYOK changes, Mantle, new model families, endpoint overrides, or real AWS tests.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-catalog-management`: Bedrock connection, rotation, manual entry, listing feedback and explicit health; no automatic post-create check for Bedrock.
- `gateway-model-catalog-kind`: Enable Bedrock serving settings with exact, provider-local ID/ARN blocklist matching.
- `gateway-stack-catalog-runtime`: Bounded signed inventory and health, independent provider/target outcomes, and listing-independent Bedrock invocation.
- `gateway-configured-discovery`: Best-effort opted-in Bedrock inventory and complete-only revision-scoped caching.

## Impact

Touches catalog editor actions and client types, saved-catalog policy and listing dispatch, the catalog discovery path, their tests and the catalog guide. No new route, permission, secure slot, or SDK dependency. Stacked on the reviewed signed saved-catalog backend, not yet merged. The supervisor verified 3a's exact-head pinned Grafana storage and package results; integrate its spec deltas before these. This is a design checkpoint only.
