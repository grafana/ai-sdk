## 1. Route and manifest

- [x] 1.1 Declare `GET .../modelcatalogs/{name}/v1/models` in `kinds/manifest.cue` with the `get` check on `modelcatalogs/config` and the `limit`, `after_id` and `before_id` query parameters. Regenerate the manifest and types with the pinned generator.
- [x] 1.2 Add the route-table entry with its own telemetry label, catalog access and the Anthropic host-error writer, and share one stack-catalog lister between discovery and the new handler. Update the route-table and manifest tests for the route, its label and its declared check.

## 2. List Models handler

- [x] 2.1 Implement the handler over a `catalog.ModelLister`: query parsing and validation, alias entries, entries with every Anthropic field, ID ordering, forward and backward paging, empty catalog, fixed error documents, `no-store` on every outcome and recovery from a panicking listing.
- [x] 2.2 Test the format, escaping, empty catalog, `limit` and cursor tables, invalid queries without a listing, failures without provider text, a canceled request, a catalog above one page, and forward and backward paging through the pinned official Anthropic Go client.

## 3. Mounted and end-to-end evidence

- [x] 3.1 Exercise the production route through the protocol test host in both access modes: user, service account and access policy, anonymous refusal, missing and mismatched parent, missing key, `limit`, `HEAD`, no redirect, the namespace route not serving it, and no provider call for configured models.
- [x] 3.2 Prove that the model list shares catalog `config`'s inventory cache and returns the same IDs, and that a provider that never answers leaves the configured IDs inside Claude Code's 3-second timeout.
- [x] 3.3 Extend the Playwright catalog routes suite against Grafana: Viewer refusal, Editor and Admin listing and paging, an invalid `limit`, an empty catalog and a missing catalog, with redirects disabled.

## 4. Specs and documentation

- [x] 4.1 Add the model list requirements to the Anthropic Messages adapter capability and update configured discovery, the catalog roles and the plugin host's route and manifest counts.
- [x] 4.2 Document Claude Code discovery and the model list, with the differences from Anthropic's API, in the Anthropic Messages guide. Update the architecture walkthrough and its diagram, the glossary and the Gateway README. Run docs lint, the link tests and a Mermaid syntax check.

## 5. Verification

- [x] 5.1 Run `go vet`, `golangci-lint` and the Gateway tests, `openspec validate --specs`, and the change validation. Confirm the generated-manifest check and the plugin end-to-end run in CI on the exact head.
