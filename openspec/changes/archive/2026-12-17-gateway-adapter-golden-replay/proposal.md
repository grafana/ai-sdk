## Why

Provider parity verifies the internal stream format, but does not verify what clients of the other Gateway APIs receive.

## What Changes

- Replay committed V4 provider-part goldens through all four Gateway adapters and exercise the pinned official Go SDKs for the three native APIs.
- Check ProviderWire in both directions and document the API-specific projections.
- Do not change product behavior, provider fixtures, the packaged Docker matrix, or the mounted replay in this change.

## Capabilities

### Modified Capabilities

- `conformance-testing`: require replay and API-contract assertions at the Gateway adapter boundary.

## Impact

Uses the existing Gateway Go test task, fixture corpus, and SDK pins. No live traffic or new CI jobs. Part of #1288.
