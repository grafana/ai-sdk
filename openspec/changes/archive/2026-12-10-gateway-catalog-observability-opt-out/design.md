## Context

Gateway customer generations and model metrics describe logical inference calls. A client that captures the same call needs a per-call opt-out, but a catalog owner may require Gateway recording.

## Decisions

- Store an optional boolean on the existing catalog resource. Use the validated route parent and ordinary catalog read/write permissions. Treat omission as allowed; do not materialize a default in storage or overwrite explicit false.
- Interpret the exact singleton HTTP header only inside authenticated named-catalog inference. Reserve the name for Gateway ingress; ignore copies in ProviderWire's body-carried provider headers.
- Choose counters-only recording before binding model exports. Routing counters still use the existing authorized customer metric pipeline, without attaching it as a model SDK meter or acquiring a generation lease. There is no separate catalog routing destination.
- Do not attest to CLI capture, probe it or fall back to Gateway export if it fails.

## Non-Goals

No stack or key preferences, mode selection page, client changes, or changes to the provider protocol.
