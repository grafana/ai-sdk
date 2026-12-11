# Proposal

## Why

Issue #813 identifies a remaining difference from registered `@ai-sdk/anthropic@4.0.115`: tools can only be added by reference. Applications cannot introduce a function or provider tool during a conversation without declaring it in the initial tools list.

## What Changes

- Add optional `Tool *provider.Tool` to `ToolChange` for additions by value; keep existing reference additions and removals.
- Reuse tool conversion, map inline provider names, select the inline beta and retain cache-stable definitions across generate and stream.
- Reject emitted definitions that conflict with a restricted caller choice when fallback widens that choice.
- Preserve initial-system warnings, Vertex capability gating, and unsupported computer-tool warnings.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `anthropic-tool-options`: define inline additions, cache and mapping behavior, and choice restrictions.

## Impact

Anthropic public options and shared request conversion (direct and Foundry; Vertex continues ignoring unsupported changes), focused HTTP request tests, provider docs and parity coverage. No dependency or baseline upgrade and no frontend wire change.

## Non-goals

The adjacent #1037/#1114 work owns general system-message cache placement and keeping ordinary late system text inline. This change owns cache placement only when an inline definition is emitted. No computer toolsets, new provider tools, orchestration discovery, or live provider recordings are introduced.
