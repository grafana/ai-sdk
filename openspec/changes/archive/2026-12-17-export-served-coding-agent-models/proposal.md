## Why

A catalog can serve discovered models without any fixed entries. Today the
OpenCode and Pi recipes cannot export those catalogs.

## What Changes

- Export a snapshot of every model the selected catalog lists, without adding
  a picker.
- Distinguish loading, failure with retry, and an empty listing.
- Preserve the native config formats, key flow, usage modes, and Claude Code
  model discovery.

## Capabilities

### Modified Capabilities

- `gateway-connect-coding-agent`: OpenCode and Pi export the catalog's served
  models instead of its fixed entries.

## Impact

Gateway Connect coding agent page and guide only. No API or inference changes.
