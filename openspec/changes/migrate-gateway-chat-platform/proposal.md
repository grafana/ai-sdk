## Why

The mounted inbound conformance suite covers Chat Completions protocol translation. Platform behavior still needs equivalent evidence before the separate command contracts can be retired.

## What Changes

- Add race-enabled mounted Chat scenarios for caller and route boundaries, catalog isolation, cancellation, deadlines, reply redaction, and fallback timing.
- Reconcile the observed Chat inventory against reviewed row IDs and run the legacy contracts in shadow on the same candidate checkout.
- Require the full inbound lane in the existing source `race` check, and retire the standalone invocation only after verifying both invocations and a missing-row witness.

## Capabilities

- Modified: `conformance-testing` — require observable transport behavior and a complete, reviewed Chat inventory.

## Impact

Test code and CI evidence only. Existing Gateway routes, policies, client pins and provider fixture provenance are unchanged.
