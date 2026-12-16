## Why

OpenCode's Connect setup ships its native Chat Completions configuration. The
manual self-hosted result does not exercise the scripted continuation contract
or count as Gateway compatibility-suite evidence.

## What Changes

- Prepare a separately selectable, opt-in OpenCode 2.5.1 Linux arm64 profile
  using a pinned stock artifact and one explicit Gateway catalog model.
- Require the stock client to read an unprompted workspace marker and send it
  back through the mounted Chat route under the original tool call ID.
- Distinguish CLI completion, native continuation rejection and a blocked
  launch using bounded, sanitized evidence.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `conformance-testing`: Stock OpenCode read-only workflow on Gateway catalog
  Chat Completions.

## Impact

Test tooling and test documentation only. No product routing, client changes,
binary distribution, live inference or required CI enrollment.
