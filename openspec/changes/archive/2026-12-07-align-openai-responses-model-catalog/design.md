## Context

Issue #974 targets registered `@ai-sdk/openai@4.0.125`, Vercel commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`. Native family heuristics disagree with the canonical per-ID matrix. #907/#1026 already landed GPT-6.2 rows; retain those values. Open #1101 changes no OpenAI source and explicitly leaves #974 outstanding.

## Goals / Non-Goals

**Goals:** Match every capability consumed by Responses for all listed language IDs, dated snapshots and generic fallback IDs; retain the exact upstream warning strings and existing provider request snapshots.

**Non-Goals:** Add OpenAI Chat, change the registered baseline, expand Mantle support, expose a new public catalog API, or claim live provider validation.

## Decisions

- Use an explicit native capability table, with exact lookup then a single trailing date fallback, followed by the pinned generic reasoning/non-reasoning rows. Family rules plus overrides were rejected because independent columns have already drifted. Store undated rows and explicit aliases for identical listed dated rows, keeping the full listed lookup before stripping one suffix; verify every canonical ID through upstream-derived evidence.
- Retention is its own capability, independent of configuration updates. GPT-5.6 supports both, while generic reasoning rows support updates without retention.
- Preserve Mantle classification separately using the existing anchored family parsing and endpoint overrides. Native table changes must not accidentally change Mantle system roles, reasoning classification, or retention.
- Export a deterministic fixture by evaluating the exact pinned TypeScript catalog with Node type stripping, containing every declared language ID, added date variants and adversarial unknown IDs. Keep this in provider testdata, separate from recorded/upstream provider-event fixtures. This is catalog evidence, not recorded provider I/O. Request regressions assert serialized fields and exact warnings.

## Risks / Trade-offs

- Explicit rows require maintenance when the pin changes → generator records source SHA/package version and differential tests cover the whole declared catalog.
- Advisory IDs shrink by six Chat-only previews → constructors remain permissive; document the advisory boundary.
- Legacy warnings mention older family restrictions → preserve canonical warning text rather than inventing new wording in a parity fix.
- No affected model exists in recorded conformance fixtures → focused serialized request tests prove conversion; existing conformance snapshots guard regressions, without a live-provider claim.

## Migration Plan

Ship as a provider fix. No configuration or dependency migration. Reverting the commit restores the previous heuristics.

## Open Questions

None within issue #974's native Responses scope.
