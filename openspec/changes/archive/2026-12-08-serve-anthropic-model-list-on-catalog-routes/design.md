## Context

Catalog `config` already lists a stored catalog without building models. The host decides catalog access, checks that the route's parent is the catalog its path names, and passes the object, its resource version and the decrypted keys. `StackCatalogLister` lists the configured models, then adds eligible qualified IDs from opted-in providers through a bounded, cached inventory (two seconds, eight providers, 1,024 IDs, a 30-second per-revision cache, separate admission). Claude Code's discovery needs the same IDs in a different document and with paging.

Claude Code's documented request is `GET /v1/models?limit=1000` with a 3-second default timeout, with redirects treated as failure. It reads `id`, optional `display_name` and optional `description` from each entry of `data`, keeps entries whose `id` contains `claude` or `anthropic` (case-insensitive), and falls back to its cache when the request fails.

## Goals / Non-Goals

- A catalog's base URL lists its models for Anthropic clients, with Anthropic's response shape and paging, using the existing listing, admission and cache.
- Stay within the scope of the proposal's non-goals. In particular, add no role, no second provider listing path and no OpenAI-format route.

## Decisions

### 1. Reuse the `config` check, not a new subresource

`v1/models` declares `x-grafana-declared-authz-subresource: config`, verb `get`, so a caller who can discover a catalog can list it. A route's check is independent of its path tail: Messages already checks `messages` under `v1/messages` and Chat checks `chat-completions` under `v1/chat/completions`. `aigateway:modelinvoker` already grants `ModelCatalog/config:get`, so a caller who can discover the catalog can list it, and nothing is added to roles or bindings. A dedicated `models` subresource would need a new grant and a migration of stored roles without any new capability to protect.

### 2. A paging handler over the shared lister, not a discovery projection

`host.DiscoveryProjection` encodes a listed model slice and receives no request, so it cannot read `limit` or the cursors. Extending the host contract for one adapter is larger than the change needs. `anthropic/messages.NewModels` takes a `catalog.ModelLister` and pages and encodes what it returns. The gateway builds one `StackCatalogLister` value and gives it to both `discovery.New` and `NewModels`; the value holds one inventory cache and one admission gate, so the two routes share both.

The route table owns method, path and access. The route is `catalog: true`, so it gets the parent check and `DecideCatalog` before the handler runs, as `catalogHealth` and `catalogAvailableModels` do. The handler does not check account access. Registered without the parent check, the lister finds no stack catalog and the handler answers the fixed `500` document, so a registration mistake fails closed and lists nothing. A listing that panics is recovered into the same document, as discovery does.

### 3. Aliases are entries of their own

An alias is what a user sets as `ANTHROPIC_MODEL`, so it must be listable. Each alias is an entry with the alias as `id` and `display_name`, carrying the model's description. The canonical entry's `display_name` is the model name, or its ID when it has none. Claude Code uses `display_name` only when it differs from `id`, so an alias row falls back to Claude Code's own name for an ID it recognizes, and two rows never share a label. Qualified IDs from provider inventory are listed as `config` lists them, with the model name as their name.

The Gateway filters nothing. Claude Code's `claude` or `anthropic` match is its own rule, and filtering here would make the list differ from `config`. The guide tells operators to give models, or their aliases, such IDs.

### 4. Entries carry every field Anthropic returns

The response is `{data, first_id, has_more, last_id}`. Each entry has `type` (`model`), `id`, `display_name`, `created_at`, `lifecycle`, `capabilities`, `line`, `max_input_tokens`, `max_tokens`, `deprecated_at` and `retires_at`. The pinned official Go client marks all but `type` as required, and a strict client should decode the document. The Gateway holds none of the data behind most of them. It reports `created_at` as the epoch (`1970-01-01T00:00:00Z`, which the API allows for an unknown release date), `lifecycle` as `active`, and `capabilities`, `line`, the two limits and the two lifecycle dates as `null`. `description` is added, which Anthropic does not return and Claude Code shows. `data` is always an array, so an empty catalog is `{"data":[],"first_id":null,"has_more":false,"last_id":null}`.

### 5. Paging by ID

Entries are sorted by ascending ID. `limit` defaults to 20 and ranges from 1 to 1000. `after_id` returns the entries whose ID sorts after the cursor and `before_id` the page that ends immediately before it, and `has_more` reports whether entries remain in the direction of the request. `first_id` and `last_id` are the first and last ID of `data`, `null` when it is empty. The official Go client's `GetNextPage` pages forward with `after_id=last_id` and, when the request used `before_id`, backward with `before_id=first_id`; both visit every entry once and stop on `has_more` false.

Cursors compare IDs, so a cursor that left the list still positions the page, and a catalog that changes between requests never invalidates a cursor. Anthropic orders by release date, which the Gateway cannot offer; ID order is stable and deterministic.

An out-of-range `limit`, a non-integer `limit`, both cursors together and an unparsable query return a fixed `400` before anything is listed. Anthropic's handling of an out-of-range `limit` and of an unknown cursor is not documented in the sources checked, so rejecting is the stricter reading. Claude Code sends `limit=1000` and is unaffected. Clamping would also be defensible; the table below records the choice as unverified.

### 6. Timeout and redirects

The handler adds no timeout. Provider inventory is bounded at two seconds and cached for 30 seconds, and a busy or unavailable provider leaves the configured IDs, so the Gateway's part stays below Claude Code's 3-second default. A test with a provider that never answers proves the response returns the configured IDs inside that bound. Grafana's own latency is outside the bound, and the guide does not promise a total.

The route is a plain `GET` pattern. The canonical path is answered directly, and a trailing-slash path is another path that returns `404`. Go's mux can still redirect an unclean path such as `.../modelcatalogs/team//v1/models` (observed as `307` in the protocol test host, not covered by a test), which Claude Code treats as a failure. The guide therefore tells users to use the base URL exactly as shown.

### 7. Errors and caching

Every outcome, including errors, sets `Cache-Control: no-store`. Failures use the fixed Anthropic document with no provider text and no `request_id`: `400` for an invalid query, `424` for a stored catalog that fails its checks or lacks a valid credential (as `config` and Messages return), and `500` otherwise. A canceled request writes nothing. Grafana answers a missing catalog or a caller without the declared check in its own format, before the plugin runs.

### Parity boundary

Checked [the registered baseline](../../../../test/conformance/upstream.yaml) (commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`, ai 7.0.184, `@ai-sdk/anthropic` 4.0.111, `@ai-sdk/gateway` 4.0.157). The Vercel AI SDK has no counterpart for this route. Searching `packages/anthropic/src` and `packages/gateway/src` at that commit finds no List Models client or adapter. The only discovery there is the Gateway client's `getAvailableModels()`, which reads the `/config` document this route does not change. There is no upstream behavior to align with and no fixture, baseline or `PARITY.md` change.

The contract is therefore the external one: Anthropic's [List Models reference](https://platform.claude.com/docs/en/api/models/list), the official Go client at `anthropic-sdk-go` v2.15.0 (`ModelInfo`, `ModelListParams`, `Page[T]`), and Claude Code's documented [model discovery](https://code.claude.com/docs/en/llm-gateway-protocol#model-discovery). The pinned Go client decodes the response and pages it in both directions in the unit tests. The TypeScript and Python clients are not exercised.

Deviations from Anthropic's API, recorded in the spec and the guide:

| Anthropic's List Models API | This route |
| --- | --- |
| Newest models first | Ascending ID order |
| Release date, capabilities, limits, line, retirement dates | Epoch, `active` and `null`, because the Gateway holds none of them |
| `lifecycle` filter | Ignored; every entry is `active` |
| Cursors are model IDs | Also model IDs, compared in ID order; an unknown cursor positions the page (Anthropic's handling is unverified) |
| Out-of-range `limit` | Rejected with `400` (Anthropic's handling is unverified) |
| `anthropic-version`, `anthropic-workspace-id` | Accepted and ignored |
| No `description` | Added when the model has one |
| Aliases are not separate models | Aliases are entries |
| Errors may carry a `request_id` | Fixed documents without one |

## Risks / Trade-offs

- **More than 1,000 IDs.** A catalog can serve 1,024 IDs, aliases included, and Claude Code asks for `limit=1000`. Claude Code's documentation does not say that it follows `has_more`, so IDs past the first 1,000 in ID order might not reach the picker. Capping or raising the limit would depart from Anthropic's contract, so the guide records the gap and the stock-client evidence work can observe it.
- **`apiKeyHelper`.** Claude Code sends a credential from `apiKeyHelper` in both `Authorization` and `x-api-key`, and the platform refuses `x-api-key`. `ANTHROPIC_AUTH_TOKEN` is the supported path and the guide says so.
- **Vertex credentials.** A saved Vertex provider with a present but malformed credential keeps its configured rows and returns `200`, as `config` does today; the list inherits discovery's behavior.
- **Proof.** Mounted tests and the end-to-end suite exercise the route through the protocol test host and Grafana's declared check. Stock Claude Code showing the models in `/model` is not proven here.

## Migration Plan

No data migration. The route is additive: Viewers and anonymous callers stay refused, and the namespace routes are unchanged. Rollback removes the route; Messages, discovery and roles are unaffected. Regenerate the manifest and types with the pinned generator, and update the Anthropic Messages guide, architecture walkthrough, glossary and Gateway README together with the code.

## Open Questions

- How Anthropic's API answers an out-of-range `limit` and an unknown cursor, and whether Claude Code follows `has_more`. Neither affects Claude Code's `limit=1000` request for a catalog under 1,000 IDs.
