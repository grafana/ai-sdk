# Design

## Context

Grafana stores folderless `ModelCatalog` objects and owns their secure values. `stackcatalog.Validator` predicts which keys will survive a write; `stackcatalog.Parse` checks the public spec and the key set. On an authorized catalog route, `gateway.parentCatalog` checks the platform-supplied object's identity against the route and passes the spec, revision and decrypted values to the request. `service.SelectStackCatalog` constructs only the candidates left after routing controls. It does not use the operator registry to resolve saved providers.

The registered Vercel reference is [commit `71aa4dd0`][upstream] (ai 7.0.184, Gateway 4.0.157, Anthropic 4.0.111). At the time of this design, the [Vertex source][vertex], [tests][vertex-tests] and [Node wrapper][vertex-node] at that commit were reference evidence, not a separately registered conformance target. They use an Anthropic publisher route with project/location, global, US, EU and regional hosts, bearer auth, and `:rawPredict` or `:streamRawPredict`; the body adds `anthropic_version: vertex-2023-10-16` instead of `model`. The Go adapter’s explicit-key constructor and model-ID resolver drive the [Go Vertex middleware][go-vertex] with the Gateway’s bounded client. Saved accounts intentionally exclude the ambient auth and optional endpoint controls available in the Vercel constructor. Keep the Gateway candidate's capability policy, ProviderWire and native adapter formats unchanged.

The baseline now registers `@ai-sdk/google-vertex` 5.0.149. Its required offline Go/TypeScript differential is provider-level evidence, not proof of live Google acceptance or Gateway authorization and secure storage. Synthetic Gateway route tests cover the saved-account inference path separately.

## Decisions

### Public destination and write-only account

Extend `kinds/modelcatalog.cue` with optional `project` and `location` fields; require both for Vertex, using the shared Vertex safe path-segment and DNS-label checks. Reject these fields on non-Vertex providers. Keep known forbidden fields visible to admission where schema pruning could otherwise hide them. Reject Vertex endpoint overrides and meaningful alternate credential, auth-source and quota controls; the regular additive JSON rules still apply to unrelated fields. Do not give Vertex OpenAI compatibility settings or direct Anthropic-only grants.

Store a JSON string with `clientEmail` and `privateKey` in the existing `secure.<instance>.create` value. Use existing request/secure-value limits and the shared offline key validator, not a separate key-size policy. Reject credential or endpoint controls such as `token_uri`, `tokenUri`, a credential file or a second credential document, rather than accepting a different auth mechanism. Decode the typed fields and reconstruct a service-account document with Google’s fixed `https://oauth2.googleapis.com/token` endpoint; never pass or merge tenant JSON into the SDK document. The project in the spec is the inference target, not an inferred property of the signer. No ADC, ambient quota setting, operator key or caller key is permitted.

### Admission and platform lifecycle

On create/update, validate public shape, references and the resulting set of secure keys. Reject blank or malformed new inline Vertex credentials using offline checks only. Keep omission or the unchanged name under the same key on ordinary edits. A type transition into or out of Vertex under the same instance name requires new inline issuance; do not reinterpret the old secret. Renaming an instance requires removing the old key and creating the new one under the new name. Removal of a provider also removes or repoints references to it; removing the last provider requires deleting the catalog. The platform handles revision conflicts, replacement, cleanup, and delete without a plugin admission call. Get/list and mutation responses can return opaque names, not credential fields. No new permissions or secret lookups are needed.

Admission cannot inspect retained secret bytes or verify remote token acceptance, IAM, model access, billing or quota. Do not exchange a token or run inference during admission.

### Request-time validation, inference and errors

Only a verified catalog caller with the authorized route parent can reach selection. Apply existing preflight to the current public spec and nonempty decrypted keys. After the existing routing filters, validate saved auth material only for the candidates that survive, before any provider call. A missing/empty decrypted key or invalid selected credential or destination yields the fixed nonretryable catalog configuration error (424); never include local parser or SDK details. An invalid credential in a filtered-out candidate does not trigger construction or a token exchange.

Create call-scoped explicit-key Vertex models with the shared inference factory and policy, not the operator account registry or the BYOK decoder. The token source must live through unary or SSE completion and stop with cancellation; never use a selector-local context that ends before inference. No stored or process-global model, signer or token cache. The next request after rotation uses the new parent and credential even if an old token is unexpired. A previously authorized in-flight stream can finish on its snapshot; catalog rotation/deletion is not Google token revocation.

Token exchange is lazy, on the fixed endpoint via the bounded, nonredirecting transport. Reuse the shared Vertex pre-capture error boundary for a rejected exchange: the single-candidate response is a generic, safe upstream `502`, not a local `424` or a native inference status. Preserve cancellation, timeouts and transient failures and use the existing configured-chain fallback policy; do not log or surface raw OAuth errors, redirect targets, signed assertions or tokens. Preserve native inference output and the shared native error policies. Exact-string matching on the stored JSON alone misses parsed key fields; test both representations, JWT assertions and bearer echoes at the credential boundary. Keep safe summaries and attempt attribution, with no private physical attempt records for stack calls. Do not add a broad rewrite of successful native output.

### Routing and effective Vertex blocklist identity

Listed IDs and catalog aliases still win before the qualified lookup. Keep the existing candidate chain, filters, order, deduplication and attempt bounds. An eligible unlisted selector carries its literal suffix to the existing Vertex adapter and has no implicit fallback. Inventory is not consulted for routing.

Compare blocklist entries and targets both literally and, only for Vertex, by exact equality after `anthropic.ResolveVertexModelID`. For example, `claude-sonnet-4-5` and `claude-sonnet-4-5@20250929` resolve to `claude-sonnet-4-5@20250929` (see `providers/anthropic/models_test.go`). Apply this to listed primary/fallback conflicts, unlisted invocation (including explicit fallback IDs), and exclusion of any future inventory rows exposed as qualified selectors. Retain the supplied spelling for public IDs and stored specs; keep other providers' literal comparisons. Do not lowercase, match prefixes, discover upstream aliases, or infer that distinct resolved versions are the same. Distinct literal blocklist entries may cover the same effective ID; the existing size and duplicate-spelling checks still apply.

### Listing boundary

Configured Vertex rows appear in catalog `/config`. Vertex contributes no inventory rows at first; other supported providers in the same catalog continue listing. Existing health and available-models return `notChecked` for Vertex, with no Vertex listing, token exchange or inference. The named available-models action returns an empty array; existing writer permissions and budgets remain unchanged.

A later management change owns the write-only form, versioned edits, manual model entry and picker, and any supported listing. Google documents a paginated [publisher listing][publisher] whose parent is `publishers/{publisher}`, not a project. It cannot prove tenant entitlement or inference health; an unmatched target from that source alone is not an unknown model. Any future listing needs separately verified permission and response semantics, bounded listing-only I/O with the named saved account, and the same routing eligibility filter for qualified discovery.

## Trade-offs and rollout

- Offline checks cannot tell a writer whether Google will honor the saved account. Report a remote rejection only when invoked, without a token response dump.
- Call-scoped token sources exchange more often than a long-lived cache. Rotation on the next request and clear account isolation take precedence.
- Exact comparison after an existing resolver protects known alternate spellings without claiming family-level blocking. Pin the real resolver pair in a regression test.
- Regenerate CUE artifacts without changing the version, routes or permissions. Build on the verified operator inference candidate, not request BYOK. No credential migration or dependency on later management work.

[upstream]: https://github.com/vercel/ai/tree/71aa4dd03a840c9a98bc7426402a96fb9fe147c2
[vertex]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.ts
[vertex-tests]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.test.ts
[vertex-node]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider-node.ts
[go-vertex]: https://github.com/anthropics/anthropic-sdk-go/blob/v2.15.0/vertex/vertex.go
[publisher]: https://docs.cloud.google.com/vertex-ai/docs/reference/rest/v1beta1/publishers.models/list
