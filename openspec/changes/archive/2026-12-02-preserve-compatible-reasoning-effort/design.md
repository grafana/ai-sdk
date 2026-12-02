# Design

## Context

Registered upstream is `@ai-sdk/openai-compatible@3.0.96`, Vercel commit `0411a13df36b20bf6c67c82c1056e99d0e48257b`. Its chat model selects provider effort whenever not undefined, including null and empty strings, then custom root reasoning; the conditional spread preserves raw fallback. Upstream tests at lines 1752–1835 cover null, precedence, omission and raw null. Provider adapters have mixed coverage in PARITY.md.

## Goals / Non-Goals

Preserve provider effort presence through JSON decoding, namespace merges and request serialization. No new stream parts, raw verbosity behavior, mapper or baseline update.

## Decisions

Use a field-level `Effort` type. Its zero value omits the JSON member, `EffortNull()` sends null and `EffortValue(s)` sends the supplied string, including `""`. JSON methods on this field let embedding structs use ordinary Go encoding and decoding.

Merge explicit effort state atomically so a later namespace's null or string replaces earlier values. Allow raw effort only when resolution produces no typed/root value; retain the existing unsupported warning for a raw value shadowed by typed/root reasoning. Other protected fields keep their behavior.

Use focused request snapshots and HTTP tests with synthetic responses, explicitly not recorded provider fixtures. The matching upstream unit tests contain no reusable captured provider fixture. Existing conformance requests are checked by parity-check.

## Risks / Trade-offs

Changing the alpha Go field type requires callers with string literals to migrate. Explicit empty strings preserve upstream's distinction between a supplied value and an absent one.

## Migration Plan

Replace `ReasoningEffort: "high"` with `ReasoningEffort: openaicompatible.EffortValue("high")`. Leave the field unset to inherit top-level reasoning.
