# Design

## Context

The transform chain runs synchronously after orchestration. Some errors are observations; others already prevent an invocation from succeeding. A consumer stop can also bypass input validation or leave a provider error pending.

## Decisions

- Record invocation failures before delivering their notifications. Keep setup-error attribution and per-step override diagnostics filterable, and do not let a transform-supplied finish confirm an upstream error.
- Check initial system roles before stream start without converting tool results. Preserve the diagnostic if an explicit startup stop prevents normal validation, without running application converters after stop.
- Pause model-output timers while the transformed read loop processes a part, then rearm with the remaining wait budget. Semantic output refreshes the timer, but metadata and pings do not. No new intake queue is needed, and caller, step, total, and tool deadlines keep their own scopes.

## Trade-offs

Provider stall detection in Go does not run concurrently with a synchronous downstream hook. The wait budget still applies when intake resumes.
