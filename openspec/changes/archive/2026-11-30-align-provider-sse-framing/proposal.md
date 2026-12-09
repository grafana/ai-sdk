## Why

Compatible, Grafana and fixture recording disagree on what constitutes a complete SSE event. Stream consumers can lose text, accept a truncated finish, or record a different sequence than replay consumes.

## What Changes

- Frame provider event data according to the HTML event-stream rules, including discarding incomplete events on clean EOF.
- Record complete SSE response bodies and replay their bytes without inferring event names or re-encoding data. Keep legacy JSONL replay.
- Leave provider payload, sentinel and finish handling, vendor readers and stream size policy unchanged.

## Capabilities

### Modified Capabilities

- `openai-compatible-stream-termination`: require a complete SSE event before considering its finish reason.
- `grafana-gateway-client`: specify the existing streaming data framing contract.
- `conformance-testing`: persist and replay successful SSE recordings verbatim.

## Impact

Nonconforming Compatible servers that omit the final blank line can no longer supply a finish reason or usage in the incomplete event. Existing captured/imported provider files and outbound UI SSE do not change.
