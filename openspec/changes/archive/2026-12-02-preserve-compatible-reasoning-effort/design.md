# Design

## Context

Registered upstream is `@ai-sdk/openai-compatible@3.0.96`, Vercel commit `0411a13df36b20bf6c67c82c1056e99d0e48257b`. Its chat model selects provider effort whenever not undefined, including null and empty strings, then custom root reasoning; the conditional spread preserves raw fallback. Upstream tests at lines 1752–1835 cover null, precedence, omission and raw null. Provider adapters have mixed coverage in PARITY.md.

## Goals / Non-Goals

Preserve provider effort presence through JSON decoding, namespace merges and request serialization. No new stream parts, raw verbosity behavior, mapper or baseline update.

## Decisions

Retain `ReasoningEffort string` for source compatibility; add `ReasoningEffortNull bool` (excluded from JSON) to explicitly select null. The null flag wins if both fields are populated. Track JSON presence privately to preserve explicit empty strings without changing the zero-valued Go struct. Custom JSON methods retain ordinary struct decoding for other fields and emit canonical reasoningEffort JSON. A pointer-only replacement would break existing string literals; an `any` field would discard type safety.

Merge explicit effort state atomically so a later namespace's null or string replaces earlier values. Allow raw effort only when resolution produces no typed/root value; retain the existing unsupported warning for a raw value shadowed by typed/root reasoning. Other protected fields keep their behavior.

Use focused request snapshots and HTTP tests with synthetic responses, explicitly not recorded provider fixtures. The matching upstream unit tests contain no reusable captured provider fixture. Existing conformance requests are checked by parity-check.

## Risks / Trade-offs

[Two public fields can conflict] → Document deterministic null precedence and test JSON round trips. [Empty string presence] → Track decoded presence and test namespace merges and duplicate keys. [Unrelated raw verbosity drift] → Keep protection unchanged, explicitly outside #743.

## Migration Plan

No caller migration is required. Existing non-empty string effort values retain their behavior; callers opt into null via the flag or JSON null. Revert the change to roll back.
