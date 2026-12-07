## Why

A future customer-only recorder needs to distinguish client-reported Claude Code requests without trusting the hint for access or changing inference.

## What Changes

- Run one protocol-based, private ingress step on authorized named-catalog inference routes.
- Recognize only the Claude Code Messages profile. Retain its bounded session and optional class independently in private context, without affecting inference.
- Do not change provider requests, verified caller identity or observation, or add session grouping or export.

## Capabilities

### Modified Capabilities

- `gateway-anthropic-messages-adapter`: Define the private ingress hint and its trust boundary.

## Impact

Only the Gateway's named-catalog Messages route is enriched. Plugin SDK mount tests are local evidence; deployed header availability and stock-client behavior need separate evidence.
