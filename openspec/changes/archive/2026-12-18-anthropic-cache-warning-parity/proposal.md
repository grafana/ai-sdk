## Why

Issue #1273 identifies indistinguishable cache warnings. Match registered Anthropic 4.0.120 without changing accepted cache markers.

## What Changes

Report exact context names and breakpoint counts; compare complete warnings with pinned upstream synthetic requests.

## Capabilities

### Modified Capabilities

- `anthropic-prompt-caching`: exact diagnostics for ignored annotations.

## Impact

Anthropic validator and synthetic conformance harness. No public API or wire schema changes.

## Non-goals

Bedrock, cache serialization, system-message placement, and request-wide caching.
