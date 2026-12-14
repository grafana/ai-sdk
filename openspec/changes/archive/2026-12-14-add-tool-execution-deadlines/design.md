# Design

## Context

The shared text runtime reads a provider response before admitting local tools. Both new calls and calls resumed from recorded approvals use the same executor. Today that executor receives the operation context, and model output timers can stay armed until local execution finishes.

The registered upstream `ai@7.1.1` (`768cd3ac`) resolves an exact-name override before the default in `prompt/request-options.ts` and combines it with the parent abort signal in `generate-text/execute-tool-call.ts`. The stream runtime clears first and inter-output timers when the model call ends, errors, or closes. The tool deadline and model/tool boundary tests cover distinct scopes.

## Goals / Non-Goals

- Cover ordinary and preapproved local calls, including streaming output, without charging approval or scheduler queue time to a tool budget.
- Keep caller, total, and step cancellation operational. A tool deadline must not abort the step, the model stream, or sibling executions.
- No scheduler, provider transport, or Gateway policy changes. Do not detach non-cooperative executions.

## Decisions

1. Add `Tool` and `Tools` to `TimeoutConfig`. Durations use Go units and map keys are literal SDK tool names rather than upstream's `{toolName}Ms` keys. A configured override replaces the default. Like the existing Go fields, a non-positive default means unset; a present non-positive override uses Go's immediate-deadline semantics. Snapshot the map when constructing the reusable option. Agent per-call timeout settings continue to replace the reusable settings as a unit.
2. Create the child context in the common executor after scheduler admission and the existing start callback, then release it when tool execution returns. No tool timer is created when the deadline is unset. Pass the child to unary and streaming tools, leaving policy and lifecycle callbacks on their existing paths. Use the execution context for preliminary output, including blocked writes to the scheduler queue. Propagate failures through the existing tool-error result and use Go context errors rather than DOM exception text. Unary tools must return the cancellation error; streaming tools also keep the existing context check before finalizing output.
3. Disarm model timers on finish, error, and stream closure without ending provider consumption early. New semantic output on a still-open stream can rearm the inter-output timer; buffered output flush and local execution cannot. Serialize disarming and cancellation so an already-dispatched timer cannot cancel after its budget has been cleared or refreshed. Keep step and total timers intact, including for local tool work.
4. Prove signal and timer behavior with virtual-clock Go tests and compare the timeout tool-error UI path with the pinned TypeScript SDK on synthetic core models. Provider payloads alone cannot reproduce a local tool deadline; no provider recordings or request snapshots change.

## Risks / Trade-offs

Context cancellation is cooperative. A tool ignoring its context can hold a scheduler slot and delay completion. Cancellation cannot undo side effects. Keeping the operation context for scheduling and stream delivery prevents an individual tool deadline from hiding its final error event.
