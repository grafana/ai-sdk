## 1. Verify and preserve boundaries

- [x] Audit JSON helpers and compare order-sensitive and incremental paths with the registered pin.
- [x] Verify current inline key decoding and token verification; add key-ID and raw projection regressions without changing their runtime behavior.

## 2. Simplify Agent Observability

- [x] Reproduce the duplicate-value behavior in mapper and hook tests, then use standard complete-value decoding.
- [x] Preserve number literals, original bytes and strict reasoning reconstruction.
- [x] Document normalization scope and failure behavior.
