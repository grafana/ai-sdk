# Proposal

## Why

Packaged Gateway replay does not time its per-row operations. Recorded inbound replay times startup and the client workflow but cannot distinguish evidence comparison from resource teardown in the remainder of a row. Add the missing observations before proposing any optimization (phase 3 of the Gateway compatibility test plan, “Active CI delivery”).

## What Changes

- Add monotonic phase durations to the existing packaged and inbound row evidence, without changing report or comparison behavior.
- Keep observations for phases that run and settle unsuccessfully; leave phases that never ran absent. Do not change CI jobs, resource lifetimes, commands, fixtures, or public-evidence output.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `conformance-testing`: Describe the additive timing evidence for packaged replay and mounted inbound rows.

## Impact

Only Gateway conformance runner evidence and its offline tests. No public SDK, provider protocol, or runtime changes.
