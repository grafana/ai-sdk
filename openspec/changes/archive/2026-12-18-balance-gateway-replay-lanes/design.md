## Context

The registered provider baseline and full packaged ProviderWire inventory are unchanged. The shard planner is independent and this change adds no dependency on it.

## Decisions

- Round-robin within each client so replay lanes mix TypeScript and Go while final results remain in inventory order.
- Use an authenticated sidecar HTTP listener bound to container loopback and reuse the existing host-loopback forwarding pattern. Each pooled connection owns one tunnel; individual control commands do not spawn Docker processes.
- Preserve independent active fixtures, native request checks, stray detection and cleanup. Keep persistent SDK drivers out of this change.
