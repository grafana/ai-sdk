# Design

## Context

See proposal.md for motivation. Main f01ae275 includes #1031: provider JSON now rejects all legacy forms; the issue's original decoded-provenance premise is stale. Three Go constants remain accepted by canonical marshaling. The provider adapters consume canonical file content. GenerateText collects StreamText, and processStep currently replaces step warnings with provider stream-start warnings.

Reference: ai@7.0.186, vercel/ai commit ed1948c4d7161029bbf053f118646d92d0447b50. Read prompt/convert-to-language-model-prompt.ts and its tests, generate-text/stream-language-model-call.ts, on-warning.test.ts and agent/default-stop-condition.ts. This is core orchestration plus provider-contract preparation; PARITY.md marks both mixed.

## Goals / Non-Goals

**Goals:** Observe legacy aliases through existing result surfaces and send canonical content consistently to direct and remote models.

**Non-Goals:** Restore removed JSON compatibility, accept additional legacy image/ID variants, introduce callbacks or logging, change UI SSE, or claim live provider conformance.

## Decisions

1. Collect diagnostics while copying and normalizing the sanitized effective prompt before retry. Preserve original messages so the next model step sees the same legacy provenance, including PrepareStep replacements and generated tool results. No hidden provenance field is needed now that JSON legacy reads are rejected. A decoder-level warning store would contradict #1031 and complicate canonical round trips.
2. Initialize each step with prompt warnings. When stream-start arrives, combine a fresh prompt-warning slice with provider warnings. Keep the existing start-step timing and retry boundary; one prompt occurrence produces one warning per actual step, not per attempt.
3. Use the exact registered extension table for missing file-url media types rather than the platform MIME database. Preserve explicit typed media types and tagged DataContent, including reference data; this is a Go representation adaptation because the aliases already take canonical fields. Canonical marshaling code remains unchanged.
4. Retain strict V4 JSON and unsupported image/ID forms, documenting the boundary. The Agent default stop-limit diagnostic remains a named gap; implementing a callback or selecting a new result-warning policy requires a separate API decision. No logger exists to suppress in Go.
5. Focused mock-model tests establish warning order, retries, effective per-step prompts, provider request projection and caller isolation. Existing conformance/UI checks guard unchanged wire behavior; warnings are not UI chunk fields, and invented provider recordings would not prove this surface.

## Risks / Trade-offs

- Direct providers previously ignored the typed aliases that the remote model serialized as canonical files → normalize at the core boundary and assert the exact model-call prompt in tests.
- Diagnostics disappear after callers explicitly marshal/decode an alias into canonical content → intentional: the serialized value is canonical and no longer deprecated.
- No support for legacy image/ID JSON or default Agent limit diagnostic → register precise gaps instead of silently extending API or reinstating removed decoding.

## Migration Plan

No API migration or dependency change. Applications can replace the warned typed aliases with ToolContentFile and the same tagged data. Reverting the change restores silent aliases; no persisted format changes.
