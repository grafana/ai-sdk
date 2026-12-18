## Context

The command contract already uses the official clients through the test-only
platform host and the race-built Gateway plugin. Recorded replay answers a
different question: it compares successful native recordings and SDK outcomes,
not the cause of transport termination or rejection.

## Goals / Non-Goals

Prove causality in the existing platform owner without adding recordings, a
test mode to the product, or a new required lane.

## Decisions

- Observe the specific native response used by each trial. For a held stream
  omit terminal events, require first client text while the native response is
  still open and not finished, then require premature close after explicit abort
  and before teardown. A completed stream through the same path is the negative
  control; no elapsed-time sleep is needed to infer that the response is open.
- Use the same service-account bearer as the successful Go SDK calls for route
  probes; never use the backend's fake key as an inbound credential. Compare
  unauthenticated rejection with authenticated method rejection, absent path,
  and Chat POST validation. Count native requests before parsing their body.

## Risks / Trade-offs

- A timeout or test cleanup could be mistaken for caller abort. Keep the
  explicit abort signal separate from the safety bound and require the native
  observation before leaving the SDK iterator. Check monotonic elapsed time
  so a delayed timer cannot let the proof overlap the host deadline.
- The test host is not deployed Grafana. Keep this proof scoped to the current
  test host and plugin path; do not infer deployed authorization behavior.
