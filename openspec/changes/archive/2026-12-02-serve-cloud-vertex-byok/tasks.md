# Tasks

## 1. Verify the dependency

- [x] 1.1 After authorization, stack on verified operator Vertex and explicit-key SDK heads; recheck `test/conformance/upstream.yaml`, validate these deltas against the resulting spec base, and record the shared local key-validation, safe exchange-disposition and lifetime seams. Pause if the seams cannot support a request-bound exchange without duplicating OAuth. Check Bedrock overlap in outbound transport, routing targets and command fakes before editing shared files.

## 2. Decode and execute request accounts

- [x] 2.1 Extend `byok` decoding and the existing selector/compose path for Vertex. Cover malformed unused accounts, key/destination errors, whole-map validation, ordinary casing/null/duplicates, inert additive data, explicit conflicts and `models`/`only`/`order` with the existing attempt bound. Verify rejection is a fixed credential or selector error with zero I/O and that configured, saved and BYOK-discovery routes cannot use this shape.
- [x] 2.2 Reuse the operator Vertex candidate with request-owned explicit keys and native-option/header protections. With a fake transport, check the fixed OAuth audience/destination, signed identity and bearer, no redirects, regional/global/US/EU routing, safely escaped model data, query-free unary/streaming native paths and body version, and no host controls on inference. Pair rejected Vertex account headers and consumed option errors with harmless headers/options and unaffected direct-provider requests.
- [x] 2.3 Exercise locally malformed versus `invalid_grant` versus native inference refusal in unary and streaming. Assert exact exchange/inference counts and existing envelope/attempt semantics for failed-then-selected and exhaustion, no new eligibility for local or unrelated failures, native 401/403 terminal behavior and retryable inference/preflight behavior. Assert a post-commit part/error or downstream rejection cannot dispatch any next exchange or inference.
- [x] 2.4 Prove blocked exchange cancellation and bounded token body reads, no late dispatch, SSE survival beyond setup followed by clean close, and request isolation with two signers plus a configured operator account. Repeat a key in a later request to detect cached tokens; run these tests under the race detector.
- [x] 2.5 Exercise normal account evidence in `service/selection_test.go` and `model_observability_test.go`: ordered matching observations only, native result identity unaffected, no account/catalog identity, safe exchange-stage summary and no raw OAuth material in any diagnostics or observation sink. Verify fixed metric cardinality and closed structured logs/metadata-only exports separately from the configured-key-only policy for native summaries. Document the server's BYOK-only boundary, fixed endpoints and failure semantics in the Gateway guide; update the architecture and glossary where their descriptions change.

## 3. Verify clients and the real plugin path

- [x] 3.1 Extend the independent Go client type and godoc. Compare Go typed/raw and exact-pinned TypeScript unary/streaming HTTP captures, including mixed-provider order, canonical nested fields, selector headers and unchanged valid direct-account JSON. Prove no Gateway server dependency or extra request. Document caller-owned request metadata and verify Go credential-aware capture with dummy values.
- [x] 3.2 Extend the authenticated platform command tests, using the fail-closed native CONNECT harness and dummy-only OAuth/inference fakes. Both clients must prove unary and SSE output, ordered account selection/exhaustion, correct `gateway.execution` and routing identity, no account borrowing or unauthorized discovery, and preserved native metadata and stream commitment. Keep synthetic inputs out of recorded and upstream conformance fixtures.

## 4. Validate the integrated slice

- [x] 4.1 Run strict OpenSpec validation, affected Gateway and Go client module/race checks, `mise run test-ai-gateway-command`, `mise run test-providerwire-v4` and `mise run parity-check`. Report exact pin and head, proof boundaries and any gaps; fake token and model transports do not prove live Google or Vercel private-service behavior.
