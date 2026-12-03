## Why

A future customer-only recorder needs to distinguish client-reported Claude Code requests without trusting the hint for access or changing inference.

## What Changes

- Recognize the Claude Code session header on authorized named-catalog Messages requests, in private request context only.
- Ignore missing, malformed, oversized and ambiguous hints without affecting inference.
- Do not change provider requests, verified caller identity or observation, or add session grouping or export.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Define the private ingress hint and its trust boundary.

## Impact

Only the Gateway's named-catalog Messages route is enriched. Plugin SDK mount tests are local evidence; deployed header availability and stock-client behavior need separate evidence.
