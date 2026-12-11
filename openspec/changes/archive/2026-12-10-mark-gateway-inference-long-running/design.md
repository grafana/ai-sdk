## Context

The Gateway applies a shared absolute inference request budget before model selection. On older hosts, Grafana's 60-second route deadline wins when it expires first; flushing a stream does not remove that deadline.

## Goals / Non-Goals

- Enable inference past 60 seconds on supported Grafana hosts without changing routes or permissions.
- Preserve the Gateway budget for both modes and keep all other operations under their existing host policy.
- Do not upgrade the app-sdk, add routes, or change deployment or drain configuration.

## Decisions

1. Add the raw Boolean `x-grafana-long-running` extension beside the existing OpenAPI operation metadata. Grafana matches the method and path without inspecting the body, so one marker covers both modes. The pinned app-sdk already preserves this extension in the generated manifests.
2. Keep the command test host's legacy deadline mode. Opt into manifest-based deadline selection separately, and pass it the generated manifest. Exercise a stream to its terminal event after an unmarked operation hits the same simulated deadline.
3. Keep the synthetic command test distinct from real Grafana acceptance. The opt-out removes the route timeout, not client or proxy limits; Grafana or proxy restarts can still interrupt in-flight requests.

## Risks / Trade-offs

- Older hosts ignore the extension. The Gateway budget remains an independent upper bound and does not extend their route deadline.
- Manifest-driven command tests catch wiring and completion regressions, not the behavior of a tagged Grafana process or deployment.
