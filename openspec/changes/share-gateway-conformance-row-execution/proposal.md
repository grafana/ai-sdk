## Why

Gateway conformance repeats row selection, client dispatch bookkeeping and reporting across ProviderWire and recorded inbound replay. This makes it easy for a new protocol to weaken invocation, native request or SDK outcome evidence.

## What changes

- Select executable rows once and share the execution lifecycle and inventory reconciliation.
- Keep protocol-specific native and SDK outcome checks, with a separate inbound continuation loop.
- Keep Grafana container and platform test host preparation and cleanup explicit.
- Evaluate the three parallel-tool recordings with the same immutable inputs and reference outcomes; distinguish targeted runs from whole-matrix verification.

## Non-goals

No Gateway product behavior, upstream dependency pins, fixture rewrites, new acquisition, required check retirement, or execution-target portability changes.

## Capabilities

- Modified: `conformance-testing`.

## Impact

Gateway conformance tooling and harness tests. The existing commands and independent direct and legacy checks remain available.
