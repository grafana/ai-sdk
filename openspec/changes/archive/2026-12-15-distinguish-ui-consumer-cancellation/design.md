# Design

## Context

Main `39ce1496` registers `ai@7.1.4` at `5d87b5fc94f9fb35bb86dd8889ae6727b85759d8`. The cancellation implementation and tests retain the behavior of the initial ai@7.1.1 design reference (the intervening edits only remove TypeScript casts and an unused test import). Its `handle-ui-message-stream-finish.ts` and tests distinguish reader cancellation only while the declared outcome is unknown; observed abort and processing failure win. The Go composed stream currently blocks on forwarding and exposes neither consumer cancellation nor writer context. `PipeUIMessageStreamToResponse` already drains after failed writes.

## Goals / Non-Goals

Goals: opt-in cancellation for composed streams, stable existing constructor/channel shape, bounded SDK forwarding, partial callback state, deterministic producer cleanup tests.

Non-goals: changing `StreamText` producer-context semantics, adding the complete upstream outcome API, changing `Merge` from synchronous to asynchronous (#181), or cancelling arbitrary noncooperative user goroutines.

## Decisions

- Add `CreateUIMessageStreamWithContext(context.Context, CreateUIMessageStreamParams)` and delegate the existing constructor with `context.Background()`. This follows Go context-first APIs and avoids adding a context to a long-lived configuration struct or replacing the channel return type.
- Add `UIMessageStreamWriter.Context()`. The context-aware constructor derives a cancellable writer context and cancels it at completion. Producers and merged sources must honor it. A merge returns on cancellation without spawning a drainer; a raw channel has no general cancellation protocol. The owner must cancel its source and drain intermediate adapters such as `ToUIMessageStream` until they close. The HTTP guide shows cleanup inside Execute.
- Add a zero-valued `IsCancelled bool` to callback state. Capture cancellation in the forwarding owner, before producer cleanup changes the outcome. Observed abort, returned Execute error, or assembly failure suppress it. Finish/error chunks alone do not suppress it: upstream does not infer completed/failed from those chunks. A direct probe against installed ai@7.1.4 confirmed both return unknown outcome with isCancelled true. An Execute failure published before cancellation also suppresses it; cancellation errors caused by the consumer context do not become producer failures.
- Reuse the existing callback assembler and preserve partial buffered observations. No new SSE chunks or fields are introduced. A callback snapshot may include buffered chunks processed before cancellation, as upstream can process ahead of a reader.
- Keep `ToUIMessageStream` unchanged: an independently cancellable model stream can be merged into the context-aware composed stream. This package supplies the explicit composed consumer surface requested by #294.
- Test channels with synchronization instead of sleeps, HTTP disconnects with an actual local server, and schema/React behavior through the existing integration harness. Fixtures are provider-independent; no provider recordings are synthesized.

## Risks / Trade-offs

- User Execute code may ignore cancellation or block outside writer operations → document cooperative cancellation and test context-aware producers; the SDK still closes its output/calls finish promptly.
- Cancellation racing a producer terminal event has an ordering boundary → only outcomes observed/published before the consumer cancellation decision suppress the flag; deterministic tests establish each ordering.
- The broader upstream public outcome API is absent → classify this as a scoped Go adaptation, without claiming full outcome parity.

## Migration Plan

Existing calls are unchanged. Opt in with the new constructor and use `writer.Context()` for producer work. HTTP handlers can pass `r.Context()` as the consumer context. Rollback consists of using the existing constructor again.
