## Context

The executor already records one ordered decision per routed candidate. A single-candidate call synthesizes that decision at the model boundary. The trace and metric pipelines have independent stack ownership and delivery gates.

## Decisions

Use the executor's candidate order after routing filters and deduplication. Count one call when its selection decisions are known, one attempt for each candidate decision and one fallback call when position two was reached. Classify calls and fallback calls by their last decision. A selected stream can subsequently fail during delivery. Selection statistics describe the routing decision.

Use the stack catalog's object name and bounded position and outcome for counters. Keep provider and model IDs out of metric dimensions. Attach the selected position and eligible configured identifiers only to the generation. Skip unlisted model strings and identifiers containing known credentials. Use the existing SDK cardinality limit and overflow series in each stack.

The registered @ai-sdk/gateway 4.0.157 implementation and tests exercise a Gateway client. This host-side policy has no matching upstream backend contract. Client requests, execution overview, fallback and SSE remain governed by their existing tests.

## Risks / Trade-offs

A transport retry inside a candidate is invisible to the selector. A second client request is a separate invocation. Acquired customer pipelines can lose measurements after disablement or export failure. Overflow preserves totals and loses individual dimensions.
