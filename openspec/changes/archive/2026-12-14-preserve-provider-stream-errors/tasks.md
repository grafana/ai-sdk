# Tasks

Implementation starts only after approval of the representation, recovery policy, and Bedrock disposition in the design. No boxes are completed by the investigation.

## 0. Resolve the shared contract

- [x] 0.1 Coordinate the same transport-failure signal with the failed-step callback design. Confirm the marker distinguishes fatal processing failure and native failed completion from recoverable errors; record the agreed contract and any approved Gateway-visible delta before implementation.

## 1. Provider-domain contract

- [x] 1.1 Add structured stream details to the provider-domain error. Verify Go inspection, JSON round-trip, absence vs. empty fields, string and numeric code, explicit false retryability, and in-process cause identity. Prove initial HTTP failures and pre-existing typed errors keep their behavior.
- [x] 1.2 Add the accepted-payload normalization rules. Verify nested/flat forms, explicit metadata precedence, exact-message inference, conservative unknown metadata, and that malformed/typed local errors are not reinterpreted.

## 2. Adapter behavior

- [x] 2.1 Add focused Anthropic SSE regressions for HTTP 200 first native error with/without pings, malformed-first setup, true non-2xx, explicit and mapped post-handoff fields, unknown types, and error followed by completion. Preserve setup/fallback classifications.
- [x] 2.2 Add focused Bedrock frame regressions for modeled exceptions and mapped evidence, an intact but malformed exception followed by valid completion, corrupt or truncated framing, and the approved exception cutoff. Check the existing evidence transform protects added fields.
- [x] 2.3 Add focused OpenAI Responses regressions for early and late top-level/tagged nested errors, quota, string `"503"` versus numeric `503`, and untagged legacy cutoff. Exercise `error → response.failed` with `length`, retained usage, and duplicate suppression. Exercise shared Mantle wrapping without a live call.
- [x] 2.4 Add compatible Chat regressions for a status-less code, code-derived status/retry, a valid JSON error envelope with invalid object-valued code, and error followed by valid content and finish. Keep reader/framing errors distinct from individual malformed events.
- [x] 2.5 When pinned upstream fixtures or authentic recordings cover the case, establish failing provider-part conformance before adapter changes. Update both Go comparator and TypeScript recorder to compare stable native fields without requiring status. Compare provider-supplied status/retry at that boundary; use focused cases against pinned core normalization for inferred fields, including a status-less code and `"429"`. Keep setup and typed local failures separate, and record any fixture gap.

## 3. Orchestration and projections

- [x] 3.1 Separate notification from outcome. Verify error before/after finish, cleared error windows, fatal error then cleanup finish, error then cancel before late finish, error then EOF, retained usage, and error identity/count across callback and stream.
- [x] 3.2 Verify StreamText, GenerateText, and Agent on recovered stop, native failed length after an error, and recovered choice violation. No preceding error is the unchanged control for native failed length. Prove no new approvals/tools/model calls on failure even with all calls resolved and stop conditions allowing continuation. Document collector semantics.
- [x] 3.3 Verify direct and selected fallback paths do not replay a handed-off stream, buffered fallback keeps its separate policy, and initial HTTP/setup errors retain existing retry behavior.
- [x] 3.4 Add deterministic frontend scenarios with `parseJsonEventStream` and `uiMessageChunkSchema`; assert error/later content/finish and non-terminating reader assembly separately from the pinned Chat client's error state. Do not suppress error chunks to make the hook recover.
- [x] 3.5 Verify ProviderWire and affected native Gateway projections preserve commitment, public category for compatible `code: "429"`, and authorized Anthropic summaries with scalar `data`; add credential canaries. Stop for approval if either projection must change.

## 4. Cross-module verification

- [x] 4.1 Run applicable mise build, vet, lint, test, integration, and parity checks against the registered baseline. Verify every affected module and the Gateway's dependency and policy boundaries.
- [x] 4.2 Record only approved durable divergences in `knownGaps` or their owning specs; update `PARITY.md` only if coverage status or evidence location changes. Verify pinned baselines and fixture provenance before archiving.
