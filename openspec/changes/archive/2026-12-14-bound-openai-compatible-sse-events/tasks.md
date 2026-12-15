# Tasks

## 1. Regression evidence

- [x] 1.1 Reproduce missing rejection with synthetic HTTP streams; cover a cumulative stream larger than the event budget.
- [x] 1.2 Cover exact boundaries, framing, Unicode, and early failure in the reader, and validate error propagation with the pinned frontend SSE parser.

## 2. Implementation and verification

- [x] 2.1 Implement the parameterized internal reader budget and route the fixed Compatible default through its terminal stream error path.
- [x] 2.2 Document the limit and verify the provider, shared reader, and frontend. Preserve the pinned conformance fixtures.
