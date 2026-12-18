# Design

## Context

Provider stream errors are observable before their recovery window closes. A transform can buffer or rewrite those events and later emit them while handling an unrelated failure.

## Goals / Non-Goals

- Preserve confirmed outcomes and invalid invocation diagnostics independently of what observers receive.
- Leave retry policy, cancellation precedence, and UI framing unchanged.

## Decisions

- Distinguish a confirmed step failure from a pending provider error. Settling a graceful stop retains the former without recording an unfinished step.
- Give each terminal setup emission its own error wrapper. Preserving or wrapping that emission retains its cause; replaying an earlier recovered event cannot claim that setup failure even if the source reused the same error object. An unchanged emission is unwrapped before notification and result recording.
- Validate fixed invocation options independently of transforms. Per-step validation and provider setup errors can still be filtered.
- The registered reference has no equivalent result error accessor or provider failure disposition; retain the Go failure contract while keeping UI events separately transformable.
