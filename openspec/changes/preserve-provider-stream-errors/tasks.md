# Tasks

Implementation starts only after approval of the representation, recovery policy, and Bedrock disposition in the design. No boxes are completed by the investigation.

## 1. Provider-domain contract

- [ ] 1.1 Add structured stream details to the provider-domain error. Verify Go inspection, JSON round-trip, absence vs. empty fields, string and numeric code, explicit false retryability, and in-process cause identity. Prove initial HTTP failures and pre-existing typed errors keep their behavior.
- [ ] 1.2 Add the accepted-payload normalization rules. Verify nested/flat forms, explicit metadata precedence, exact-message inference, conservative unknown metadata, and that malformed/typed local errors are not reinterpreted.

## 2. Adapter behavior

- [ ] 2.1 Add focused Anthropic SSE regressions for first-frame preflight, explicit and mapped native fields, unknown types, malformed frames, and error followed by completion. Preserve current setup/fallback boundaries.
- [ ] 2.2 Add focused Bedrock frame regressions for modeled exceptions and their mapped evidence, malformed payload with intact framing, corrupt or truncated framing, and the approved exception cutoff policy. Verify the existing evidence transform does not expose added fields unsafely.
- [ ] 2.3 Add focused OpenAI Responses regressions for early and late top-level/tagged nested errors, quota, a late error followed by usage and `response.failed`, duplicate suppression, and the untagged legacy-envelope cutoff. Exercise shared Mantle wrapping without a live call.
- [ ] 2.4 Add compatible Chat regressions for a status-less error with a code, code-derived status/retry, malformed-then-valid chunks, and error followed by a finish. Keep reader/framing errors distinct from individual malformed events.
- [ ] 2.5 When matching pinned upstream fixtures or authentic recordings exist, establish failing provider-part conformance before adapter changes and compare stable message/type/code/status/retry regardless of status presence. Preserve provenance; otherwise use focused synthetic tests and record the remaining replay gap.

## 3. Orchestration and projections

- [ ] 3.1 Separate error notification from final outcome. Verify error before/after finish, error followed by valid data/finish, EOF with error vs. without error, cancellation, retained usage, and that callback and stream observe each error once.
- [ ] 3.2 Verify StreamText, GenerateText, and Agent share the approved recovery policy. Test a recovered step followed by a failing step, a recovered step still subject to tool choice, and suppression of tool dispatch/continuation on failure. Document result semantics for callers.
- [ ] 3.3 Verify direct and selected fallback paths do not replay a handed-off stream, buffered fallback keeps its separate policy, and initial HTTP/setup errors retain existing retry behavior.
- [ ] 3.4 Add deterministic frontend scenarios parsing with `parseJsonEventStream` and `uiMessageChunkSchema`, asserting error/continued data/finish fields and assembled messages. Check existing Gateway ProviderWire and native error projections for commitment, later parts, authorized diagnostics and credential canaries. Stop for approval if public Gateway behavior would change.

## 4. Cross-module verification

- [ ] 4.1 Run applicable mise build, vet, lint, test, integration, and parity checks against the registered baseline. Verify every affected module and the Gateway's dependency and policy boundaries.
- [ ] 4.2 Record only approved durable divergences in `knownGaps` or their owning specs; update `PARITY.md` only if coverage status or evidence location changes. Verify pinned baselines and fixture provenance before archiving.
