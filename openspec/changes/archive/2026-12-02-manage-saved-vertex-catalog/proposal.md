## Why

Stack catalogs can store and invoke Claude on Vertex but need a way for administrators to manage the account from the Gateway app. A publisher listing can check that the saved identity can read Model Garden; it cannot confirm that the catalog's project can invoke a particular model.

## What Changes

- Connect, edit and rotate a named Vertex account using the existing catalog API and write-only credential slot.
- Offer clearly labeled, documented Claude ID suggestions and exact manual entry on the saved account card, without probing Google.
- Use the existing explicit **Check health** action to read the first Anthropic publisher listing page with the saved identity. Keep Vertex targets unchecked and preserve the other providers' behavior.
- Discover qualified Vertex selectors for opted-in accounts only when a publisher listing row maps to an exact, documented Claude ID at the saved location.

## Impact

- Depends on the saved Vertex kind and routing contract. No new schema fields, routes, roles, custom hosts, or request BYOK changes.
- Affects stack-catalog management, runtime health and catalog-scoped discovery, not operator or namespace routes.
