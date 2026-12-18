# Proposal

## Why

A stack can save a model alias and its route, but it cannot point that route at a Bedrock model or inference profile using its own AWS account. Delivery 3a of grafana/ai-sdk#118 makes that possible without lending a tenant the plugin's AWS identity.

## What Changes

- Accept `type: bedrock` with an explicit source `region` on a saved `ModelCatalog` provider. Store one typed SigV4 credential bundle in the provider's existing Grafana secure slot. Preserve create, keep, read and full replacement through the resource API; do not add a secret field to `spec` or expose credential contents.
- Resolve explicitly listed Bedrock models and inference profiles on the selected catalog's routes. Use only the attempted instance's saved credential and the existing signed Converse runtime, including tool history, streaming and configured fallbacks. An invalid catalog does not select an operator, workload, environment, request BYOK, or other catalog account.
- Show configured Bedrock rows on that catalog's discovery route. Until Bedrock listing is implemented, return `notChecked` for its provider/target checks and no inventory IDs; do not probe AWS or imply that inference was checked.
- Leave the connection UI, live inventory and health checks, opt-in qualified selectors and blocklists for Bedrock to 3b. Do not change other provider policies, namespace routes, or request BYOK.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-model-catalog-kind`: saved Bedrock provider shape and secure-value lifecycle.
- `gateway-stack-catalog-runtime`: saved Bedrock candidate selection, credential isolation, safe evidence and the pre-listing state.
- `gateway-provider-configuration`: isolate the new saved SigV4 account from the existing operator workload account.
- `gateway-configured-discovery`: publish explicitly configured Bedrock candidates without relying on AWS inventory or exposing credentials.

## Impact

The `ModelCatalog` CUE and generated Go/TypeScript schemas, admission and stored-catalog validation, stack selection, and the listing dispatch boundary change. No new roles, routes, provider adapter, or AWS control-plane client in 3a. Add deterministic plugin-host and real local Grafana resource/API tests with dummy credentials. Document the API-only rollout and its limits; validate the design before implementation.
