## 1. Confirm scope

- [x] 1.1 Stack on the reviewed saved Vertex backend; check its generated types, credential hydration and provisional listing requirement against this delta.
- [x] 1.2 Document the exact evidence for each publisher-row-to-invocation mapping, and leave unsupported/ambiguous rows unmapped.

## 2. Manage the account

- [x] 2.1 Add the shared Vertex create/connect fields, public-only edit and write-only credential replacement. Keep resource versions, other keys and saved serving policy.
- [x] 2.2 Offer documented location-specific Claude IDs and exact manual entry using the current picker, with no Vertex inventory requests. Keep effective-ID blocking and qualified selection in the backend.
- [x] 2.3 Add frontend tests in `NewCatalog`, `CatalogPage`, `catalogSpec` and `api/modelCatalogs` for outbound bodies, type transitions in an unsaved form, secret handling, permissions, stale results, unknown location, manual IDs and no auto health on Vertex creation. Keep non-Vertex create behavior.

## 3. Check publisher listing on request

- [x] 3.1 Use the existing saved health route and named accounts; one bounded token exchange and first-page publisher GET per Vertex provider at most. Render only listing-level status and keep every Vertex target unchecked.
- [x] 3.2 Extend `stack_catalog_health_test.go` and `catalog_health_test.go` with synthetic token/listing fixtures: authenticated bodyless GET, request scope, no next page despite a returned cursor, no redirects/retries, failures and limits, cancellation, stale/rotated and concurrent parent identity, authorization and redaction. Include a valid listing without the target and a mixed-provider catalog.
- [x] 3.3 Extend `stack_catalog_inventory_test.go` to keep Vertex writer inventory `notChecked`/empty with no I/O. Preserve non-Vertex inventory and pagination tests.

## 4. Discover qualified publisher hints

- [x] 4.1 Use the existing bounded discovery path and revision-scoped cache only for eligible Vertex accounts. Intersect observed publisher rows with an evidenced exact Claude-ID/location mapping; label the result as an unchecked hint.
- [x] 4.2 Extend `stack_catalog_discovery_test.go` and `catalog_routes_test.go` for off/on, no mapped region, unknown or ambiguous rows, exact blocklist/alias shadows, partial and later-page failure, cursor and byte limits, no extra fetch on cache hit, rotation and cross-account/catalog/namespace isolation. Configured discovery and manual qualified selection must still work without a listing.
- [x] 4.3 Capture ordinary client `GET /config` decoding and selected qualified ID through its usual request path using a synthetic provider transport. Keep the existing discovery wire shape and test that neither keys nor publisher metadata are serialized.

## 5. Verify behavior

- [x] 5.1 Extend Playwright catalog-page/routes coverage against Grafana with dummy credentials and a synthetic provider boundary. Verify writer connect/edit/rotate, manual model add and qualified discovery/invocation, and secret-free reads.
- [x] 5.2 Update the catalog guide and affected architecture/glossary descriptions of health, suggestions and qualified discovery. Document OAuth exchange after an explicit click, no inference, and project setup and permissions separately.
- [ ] 5.3 Verify:
  - Passed: Gateway module under short race, Gateway frontend typecheck, Jest (165 tests), frontend and Go lint, docs lint, strict change validation, registered parity baseline validation, and authenticated command integration (113 tests).
  - Full strict OpenSpec validation reports the same five existing long-requirement warnings as the saved-catalog parent (126 passed, 5 failed at both revisions).
  - Playwright specs loaded; the Grafana run requires Docker socket access, unavailable in this checkout.
  - Full parity could not complete: the upstream checkout's required Anthropic 4.0.111 source tag was unreadable. The command integration used the registered clients; no pins or recordings changed.
