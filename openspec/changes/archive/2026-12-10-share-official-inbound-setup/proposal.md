# Share official inbound setup

## Why

The Chat and Messages tools repeat local setup and depend on the sibling SDK even when the command selects only one profile. Share the repeated mechanics without replacing explicit protocol ownership.

## What Changes

- Reuse the config-only check, screened config read and manifest pin lookup.
- Load only the selected official SDK in recording and offline generation; leave the existing generation loop independent of expectation types.

## Capabilities

No specification requirements change. The existing `conformance-testing` capability owns acquisition, independent replay and required verification.

## Impact

Recorder and offline generator tooling only. No provider request, SDK pin, fixture, mounted host or CI policy changes.
