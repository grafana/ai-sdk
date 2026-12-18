## Why

Applications with an OTLP pipeline can send generations through their existing SDK client. The middleware guide currently excludes this protocol. Immediate provider failures skip request mapping and the final generation filter.

## What Changes

Support the experimental client-selected OTel protocol for recording and preserve request capture on immediate unary and streaming errors. Document sampling, data capture and shutdown responsibilities. Exercise the SDK through a local OTLP receiver.

## Capabilities

### Modified Capabilities

- `agent-observability-middleware` covers generation spans and immediate provider failures.

## Impact

The recording middleware and its guide change. Existing hook transforms, provider identifiers, client resolution and stream lifetime retain their contracts.
