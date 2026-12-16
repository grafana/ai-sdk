## Context

This is the offline slice of #1049 in the 16 Dec Gateway compatibility
delivery plan. Main already mounts Responses. #1246 covers official OpenAI
SDKs over that mount, not Codex. External #1241 is a distinct product boundary.
See `test/conformance/gateway-codex-operator.md` for exact revisions and
source references.

The pinned Codex emits stateless HTTP Responses and correlates tools by
`call_id`, not the output item's `id`. The pinned Vercel reference
(`@ai-sdk/openai` 4.0.133, `5d87b5fc`) likewise distinguishes these fields in
its Responses input conversion and stream tests. No wire or production behavior
changes; standalone synthetic oracle tests are not provider parity evidence.

## Goals / Non-Goals

- Check proof of the HTTP route, credentials' distinct roles, model, exact
  harmless function declarations, call history, terminal events, disk outcome
  and interruption at separate public and native boundaries.
- Have no launcher, installation path, ambient credentials, live network or
  supported real-client claim in this increment.

## Decisions

1. Register two exact Codex IDs in the shared opt-in agent lane from the
   Pi/OpenCode stack. Reuse its prerequisite result and Gateway reconciliation
   unchanged. Default SDK inventory does not include these rows; a prerequisite
   failure stays `not-executed` regardless of offline test results.
2. Separate a private fixture and comparison code from launch authority.
   The fixture admits an in-place edit of a single file only; independent disk
   checks are an oracle, not the confinement mechanism. No shell or arbitrary
   directory, prompt, endpoint, client binary or trace input in the operator
   entry point. Require exact argumentless tool shapes at the wire; never
   remove unexpected stock client tools in transit.
3. Require one native request per public POST. In the interruption control
   require a visible delta, explicit interrupt of the real task, premature
   native disconnect under a hold, reaping, and a quiet bound in that order.
   A missing terminal without this chain, an extra native attempt, or a new
   public POST cannot satisfy the control. No retries are required or permitted
   in this profile.
4. Follow the existing mounted platform-host seam for a later operator run.
   No client run will be enabled based on these checks alone. A new review must
   confirm the exact stock tools and filesystem/network isolation before launch.

## Risks / Trade-offs

Typed observations permit deterministic negative tests but are not authentic
traffic. Only an independently reviewed live observer can prove their
provenance. This increment never translates them into a pass artifact. A
serving stack built from #1241, or selecting a model slug to avoid an
unsupported mode, would not by itself close the isolation or evidence gap.
