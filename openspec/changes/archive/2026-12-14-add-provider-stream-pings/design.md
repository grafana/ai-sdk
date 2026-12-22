## Context

The registered V4 provider contract defines `ping` as a payload-free part. The upstream Anthropic adapter emits it independently of raw capture; upstream orchestration forwards it without using it as output activity. Go already preserves raw Anthropic pings and uses semantic-output checks for deadlines.

## Goals / Non-Goals

- Expose keep-alives in Go without giving them output, usage or timing semantics.
- Keep existing stream protocols, including ProviderWire V4, unchanged.
- Do not change general Anthropic namespace resolution, startup error preflight, or introduce a Go smoothing transform in this change.

## Decisions

- Use the SDK's existing transient stream model: a provider discriminator and an empty concrete orchestration part. Emit it through the ordinary full stream and OnChunk, preserving lifecycle ordering but not adding content. Like upstream, a ping can open a step, but the UI mapper drops the ping itself. An application metadata callback still owns any metadata it explicitly returns.
- Keep the opt-in nullable so an explicit false can override a default. Decode ping frames at the Anthropic transport boundary because the upstream Go client has no ping arm in its message union. Preserve the bounded startup preflight and raw-before-typed ordering; preflight may defer a ping received before the first message event.
- Discard typed pings before both Gateway output validation paths (extension host and shared runtime) rather than adding wire arms to individual adapters. They neither advance the validated lifecycle nor extend the Gateway idle wait. Raw capture remains independent.
- Keep telemetry payload and usage metrics unchanged. Prometheus can count the part using its bounded ping label; structured logs already know how to count generic part types and the generation recorder ignores non-payload parts.

## Risks / Trade-offs

- Applications need a direct SDK stream to observe typed pings. ProviderWire clients do not gain a wire-level heartbeat. This is an explicit Gateway boundary, not an upstream provider contract exception.
- The shared Go Anthropic adapter uses its canonical `anthropic` namespace across direct and hosted calls. Upstream custom provider keys are a separate option-resolution surface; this change does not introduce partial support through ping alone.

## Migration Plan

No migration is required. The option defaults off.
