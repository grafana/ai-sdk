## Why

The recorded Chat lane checks a candidate against native captures, but its advisory PR job cannot block conformance and does not run in the merge queue.

## What Changes

- Check direct expectation freshness and run one full recorded Chat replay in required Gateway conformance.
- Publish the report from that invocation; do not repeat the full run or substitute an exact-row run in CI.
- Keep the standalone Chat race, direct provider, and ProviderWire gates.

## Impact

Candidate-source CI and contributor guidance only. No runtime, recorder, fixture, SDK pin, or legacy coverage changes.
