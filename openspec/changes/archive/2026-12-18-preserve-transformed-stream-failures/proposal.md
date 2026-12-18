# Proposal

## Why

A stream error can be visible to observers without failing the invocation. Transforms need to distinguish that notification from a confirmed failure or a separate failure that prevents a model stream from opening.

## What Changes

- Preserve confirmed invocation failures through transform filtering and graceful stop.
- Attribute a retained setup error to the setup failure itself, not to an earlier buffered stream error.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `stream-text-transforms`: Define error notification versus result failure under transformations.

## Impact

StreamText and agent streaming result semantics. No public type or UI chunk schema changes.
