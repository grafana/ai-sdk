# Design

## Context

The phase belongs to the Upstream-sync maintenance goal. The registered reference is
`ai@7.1.1` (`768cd3ac`). Its tool preparation orders definitions after exposure
is computed, and its call parser validates, optionally repairs once, and refines
before publishing the final input. Go uses a shared tool loop even for unary
generation and uses maps instead of insertion-ordered tool objects.

## Goals / Non-Goals

Keep provider definitions and final tool call preparation consistent across
StreamText, GenerateText, and the tool-loop agent. Caller routing, nested caller
execution, provider-owned execution, and typed schema transforms are not new
features of this change.

## Decisions

- Apply the partial order only when projecting the step's model-visible tools.
  Preserve alphabetical defaults for Go maps. Distinguish an omitted per-step
  order from an explicit empty order.
- Validate the original and repaired arguments against the tool's execution
  definition, which can differ from the advertised one for a bound caller.
  The repair callback and local replacement eligibility use only tools
  projected into the provider request; legacy caller routing is unchanged.
  A local replacement can
  change the tool name and arguments, not the ID or provider provenance. Go
  also forbids changing a provider-executed name: it identifies the provider's
  actual operation and correlates with later results.
- Expose refinement over JSON rather than upstream's inferred same-shape
  input type. Go revalidates changed bytes to enforce the same input contract
  rather than relying on TypeScript inference at runtime. The prepared call
  is the only finalized value used downstream.
- If renaming crosses static/dynamic kinds, preserve the existing SSE
  presentation kind for that ID without changing the actual Go tool kind.
  The pinned assembler uses different part lookups for the two kinds and
  otherwise creates two parts for one call. This keeps the raw start and
  finalized input correlated without changing the chunk schema. A rename
  replaces the old title, clearing it when the new tool has none.
- Approval signs and resumes against the final refined input. Unlike upstream,
  the Go approval round trip does not persist pre-refinement schema input or
  re-run refinement; refinement must preserve both schema and custom validation
  constraints for later approval.
- Pass the operation context to repair and stop waiting on cancellation. Keep
  callback failures on the invalid-call path rather than aborting the step.

## Risks / Trade-offs

- Raw deltas can differ from the final input. They still describe what the model
  streamed; UI assembly must replace them with the finalized input.
- These features act after provider parsing. A provider adapter that rejects a
  malformed response before emitting a tool-call part cannot invoke the hooks.
