## Context

The packaged runner and inbound runner already accept individual rows. Responses validates independently recorded success and terminal evidence. Direct Go replay and TypeScript typechecking, Vertex, Gateway harness tests, and expectation freshness checks are gates, not rows in this replay inventory.

The pinned upstream reference is `test/conformance/upstream.yaml` (AI SDK `7.1.5`, Gateway `4.0.167`, OpenAI adapter `4.0.134`). The same fixture inputs and pinned SDKs remain in use. Upstream supplies the behavior and recorded provider-boundary evidence, not this Go repository's CI scheduling or mounted Gateway topology.

## Decisions

- Discover the authoritative rows through their existing inventories and retain their IDs. Compare the required Responses registration independently to the runnable success rows before sharding. The terminal rows retain the same per-leg evidence checks.
- Assign longest estimated work first to the least-loaded shard using stable IDs and shard indexes for ties. Ordinary Linux CI timing medians are scheduling hints only; new rows use comparable medians or an estimate.
- Run the existing executors on assigned slices. Keep legacy and Responses build flavors separate. Independently verify Responses evidence locally; publish only the sanitized projection.
- Reconstruct the plan in the merger from the candidate checkout and require one report per shard plus the exact invocation-backed results for each shard and the full plan. A checkpoint, setup failure, or stray request cannot become a passing result.

## Rollout

The existing workflow continues to run its existing commands until a follow-up adopts the runner and merger. Neither this change nor that adoption replaces non-row gates.
