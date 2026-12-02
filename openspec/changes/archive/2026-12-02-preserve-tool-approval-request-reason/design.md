## Context

The registered reference is ai@7.0.183, vercel/ai commit 0411a13df36b20bf6c67c82c1056e99d0e48257b. Its execute-tools-from-stream.ts emits a non-null user-approval reason independently of signing. stream-text.test.ts verifies `requires operator review` on content, UI chunks and response messages. Go already reads UI reason into approval.requestReason and converts it back, but drops it when constructing requests and projecting response messages.

Core orchestration, UI/SSE and frontend interop are mixed-coverage surfaces in PARITY.md. Provider-independent snapshots and synthetic frontend scenarios are appropriate; no live provider recording is claimed.

## Goals / Non-Goals

**Goals:** Preserve a policy explanation through StreamText, GenerateText, public content, response messages and frontend history. Keep signing unchanged.

**Non-Goals:** Modify automatic-denial signing (#971), response collection (#647), or provider approval contracts.

## Decisions

Use a string Reason field with omitempty on ToolApprovalRequest, matching ToolApprovalDecision.Reason and ToolApprovalResponse.Reason. Assign it only for user-approval, then copy it through UI translation, both buildResponseContent branches and ToResponseMessages. Existing typed content embeds the request and carries the field automatically.

Keep the reason outside the signed payload. Regression tests compare identical calls with different explanations and verify the resulting signatures; no signing code changes are needed.

The existing policy API uses a string, so omitted and explicitly empty reasons cannot be distinguished. Upstream retains an explicitly supplied empty string because it checks for null; Go continues to omit its zero value. This pre-existing representation boundary is documented on the owning capability. Changing policy and provider APIs to pointers would expand scope and introduce source compatibility concerns. Nonempty strings, including whitespace, are preserved verbatim.

## Risks / Trade-offs

- Missed response projection → cover both recorded and manually constructed steps and the public converter.
- Unintentionally signing presentation data → verify unchanged signatures across reason changes and successful replay.
- Empty versus absent reason → retain the existing string boundary explicitly; do not claim exact optional-empty parity.

## Migration Plan

Additive exported field and optional JSON member. No state migration is necessary. Reverting propagation restores prior omission.

## Open Questions

None for nonempty request explanations. A future optional-value API design could address explicit empty strings across approval policy inputs.
