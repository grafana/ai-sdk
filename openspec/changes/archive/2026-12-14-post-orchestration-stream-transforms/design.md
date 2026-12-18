# Design

## Context

The registered reference is Vercel ai@7.1.1 (768cd3ac). Its transforms run after local tool execution has produced stream parts and before structured output and event processing. The existing Go provider transform only sees raw model events. This phase implements the base stream capability; upstream retry-attempt boundaries do not have a Go counterpart here.

## Goals / Non-Goals

- Share transformed parts between result recording and presentation without feeding them back into the executor.
- Preserve the default stream and raw provider middleware.
- Do not add mid-stream retries, steering, or Gateway configuration.

## Decisions

- Use a streaming-only variadic option with per-call factories. Hooks process one part at a time and emit synchronously; a Go channel per stage would require extra coordination to close the source gate before another part can enter. Tool sets and referenced part payloads are read-only to hooks.
- Transform the public step output before result projection; keep raw execution state separate. Advance eligibility uses original outcomes, while history uses the projected step. A transform that changes tool call identities MUST keep corresponding history parts coherent.
- Keep source cancellation separate from the downstream stream so stop can retain in-flight output and flush. A caller cancellation or hook error does not run remaining flush callbacks. As in upstream, stopping does not fabricate terminal parts: a hook that wants a completed step must emit its content and step boundaries and a finish.
- Model-step output conversion runs on the recorded result part after execution. The tool execution callback still describes the original execution; a conversion failure fails history recording without executing the tool again. Approval results resumed before the first model step use the original result in the initial prompt while still allowing presentation changes.
- Include word and line smoothing and a custom prefix detector. Go's detector can use regular expressions or locale-aware segmentation without adding browser APIs. Go delays respect context cancellation; zero delay is useful for deterministic tests. Ping is not a content boundary.

## Risks / Trade-offs

- A transform that withholds a step boundary can break recording, so hooks must forward lifecycle boundaries in order and emit buffered step content before the matching end boundary.
- Callbacks execute inline; blocking user hooks cannot be preempted. Hooks should honor their context and must not retain the emitter.
- The transform is opt-in. Existing providers, tool callers, and Gateway configurations need no migration.
