## Why

The Vertex model picker should reflect what the named saved account can read from the Anthropic publisher catalogue, rather than display static examples. A publisher listing is not proof that the project can invoke a model.

## What Changes

- Open the existing writer-only provider listing from the saved Vertex picker; keep exact manual entry even if the list is missing, incomplete or refused.
- Suggest only IDs observed in a bounded listing and mapped to documented Claude IDs for the saved location.
- Keep health listing-only and configured discovery unchanged. Do not send a model request, count tokens, or probe entitlement.

## Impact

No new route, permission, credential field, client protocol, or provider invocation behavior.
