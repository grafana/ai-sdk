## Context
Registered baseline: ai 7.1.1, vercel/ai 768cd3ac4d4940cfe989a32d48dd3701d2ab835e. `packages/ai/src/ui-message-stream/to-ui-message-stream.ts` tracks the first mismatch in the current and earlier steps and logs once at a later emitted reasoning-start. Its warning tests cover default redaction, matching text, suppressed reasoning, same-step reasoning, pre-step approval execution, and invalid calls. Go uses err.Error() for model error text, as already documented in the baseline.

## Goals / Non-Goals
Match detection and warning content, with per-stream state and unchanged chunks. No new global logger or mutation of generation results after their completion.

## Decisions
Expose `OnUIMessageStreamWarning(func(provider.Warning))` as an opt-in synchronous callback in the UI conversion goroutine, before the triggering chunk is forwarded. This is an explicit reporting adaptation: upstream logs globally by default; Go does not log when no callback is registered. A callback fits existing stream options and reports at the point history becomes unsafe. A finish-only field delays reporting; StreamTextResult.Warnings belongs to generation and can finish before UI conversion, making mutation unsafe and ownership unclear. A global slog record introduces hidden logging policy.

Track the first mismatch in the current step, promote it at start-step, retain the first earlier mismatch, and report once on a reasoning-start that passes sendReasoning filtering. Compare translated error chunks with the original application error without invoking the error converter twice. Invalid calls use tool-input-error; their suppressed follow-up tool-error must not trigger another conversion. Exclude provider-executed tools. Warnings contain the call identifier and remediation link but neither error text.

## Risks / Trade-offs
Users must register a callback to observe warnings; document this explicit difference. Callback execution delays forwarding, consistent with synchronous stream callbacks. The warning does not repair already emitted history. Keep detection local to the conversion and do not propagate it to arbitrary manually constructed UI chunks, which lack the model-facing error.

## Validation
Focused synthetic TextStreamPart tests import the pinned upstream scenarios and add provider exclusion, callback count, ordering, and unchanged chunks. No provider recording is claimed. Root race tests, vet/lint, docs, OpenSpec, and parity-check protect integration; no SSE field or provider payload changes require new wire snapshots.
