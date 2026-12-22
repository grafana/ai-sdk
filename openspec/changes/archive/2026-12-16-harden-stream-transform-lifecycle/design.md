# Design

## Context

Post-orchestration transforms execute synchronously. Producer cancellation and downstream hook cancellation are distinct, and only successfully projected steps are valid results.

## Goals / Non-Goals

- Preserve public options and streamed event types.
- Do not add synthetic model steps before orchestration opens a step.

## Decisions

- Source deadlines and transform stop share a single cancellation gate. Caller cancellation and the total operation timeout still cancel the hook context.
- A hook failure cancels the hook context so a pacing hook can return immediately. The original error, not the secondary cancellation, is retained.
- Finish collection preserves prior steps and rejects an empty result independently of filtered stream events. A step with failed result conversion is not recorded.
- Record early synthetic-step handling as a known deviation rather than adopting upstream's closed-source error.

## Risks / Trade-offs

Source stop cannot undo tool calls that already started. Queued tools and cooperative hook waits remain covered by deterministic tests.
