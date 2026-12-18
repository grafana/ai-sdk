# Design

## Context

See proposal.md for motivation. The core already uses StreamText for GenerateText and both Agent entry points. One loop decision in streamtext.go owns normal finalization. `OnFinish` is Go's existing equivalent of upstream `onEnd`.

Reference: registered `ai@7.1.1`, vercel/ai commit `768cd3ac4d4940cfe989a32d48dd3701d2ab835e`. Inspected `packages/ai/src/generate-text/{stopped-by.ts,stopped-by.test.ts,stream-text.ts,generate-text.ts,is-tool-execution-allowed-finish-reason.ts}` at that commit. The issue's 7.0.183 evidence is older than the current baseline; classification and precedence remain applicable.

## Goals / Non-Goals

Expose the reason already implied by the loop decision, with consistent results and callbacks. Do not alter UI serialization or introduce steering (#629) or deferred provider-result continuation. Existing unsupported continuation surfaces remain coverage limits of core orchestration in PARITY.md.

## Decisions

1. Use `type StoppedBy string` with `StoppedByModel`, `StoppedByStopCondition`, `StoppedByToolWithoutExecute`, and `StoppedByApproval`. Add fields on StreamFinish, GenerateTextResult and OnFinishState; Agent uses the same result types. This is additive and mirrors existing enum naming.
2. Add `StoppedBy() (StoppedBy, error)` to StreamTextResult. The empty enum is not a fifth successful cause. Abort returns the recorded abort error; a failure before finalization returns the existing stream error. For normally finalized streams, return the cause even if a recoverable stream error also occurred, preserving the distinct Err channel. A bare enum plus Err was rejected because Err intentionally does not report midstream cancellation. Existing FinishReason behavior remains unchanged. Pre-finalization errors keep the existing empty StreamFinish sentinel where emitted; this sentinel has no stop cause and is not a normal invocation completion. This is a parity-preserving Go adaptation of upstream's rejected promise.
3. Classify only at the terminal decision: interrupted or existing terminal tool-choice violation maps to model; unresolved client calls map to model for nonexecutable finish reasons, otherwise approval or tool-without-execute; no client continuation maps to approval or model; a completed runnable loop blocked by a stop condition maps to stop-condition. Keep existing stop-condition invocation and continuation behavior.
4. Inspect `ToolApprovalRequests.IsAutomatic`, including provider requests, so automatic decisions cannot masquerade as manual pauses. Existing #909 automatic denial handling is reused.
5. Recheck cancellation after OnStepFinish and stop-condition callbacks, before terminal output processing, and before normal finish publication. Cancellation initiated by those callbacks must not publish a successful cause. Completion callbacks that themselves cancel occur after completion has already been decided, as with existing semantics.
6. Adapt the upstream stopped-by test matrix into focused core tests using synthetic provider parts. They are not live recordings. Test stream part/result/callback agreement, GenerateText, both Agent methods, abort timings, and unchanged UI finish serialization. Add a schema-parsed cross-language UI scenario for cancellation from the final step callback and unchanged successful finish serialization. No provider input fixtures or existing UI chunk expectations need changing.

## Risks / Trade-offs

- Callback timing can hide a cancellation at the final step → deterministic cancellation regressions cover both final and continuing steps.
- Competing stop causes can produce misleading telemetry → explicit precedence tests combine pending approvals/unresolved calls with matching step limits.
- The root core parity surface remains mixed → this change claims only stop-cause behavior for supported loop paths, not steering or deferred-provider parity.

## Migration Plan

No caller migration is required. Existing keyed literals and accessors remain valid. Consumers can adopt the new field or accessor independently; rollback removes the additive API before release.
