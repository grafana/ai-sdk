## Why

Azure-identified models drop a `promptCacheBreakpoint` set under `openai`. Closes #1375.

## What Changes

- Azure reads `promptCacheBreakpoint` under `azure` first, then under `openai`.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: Fall back to the `openai` namespace for Azure cache breakpoints.

## Impact

Only this option falls back. Other provider-options names are unchanged.
