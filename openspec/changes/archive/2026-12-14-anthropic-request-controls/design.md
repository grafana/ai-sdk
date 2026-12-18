## Context

The pinned Anthropic adapter builds both unary and streaming requests from the same call options. The Go Messages adapter shares conversion with Vertex. The Vertex TypeScript transport drops `model`, adds `anthropic_version` and otherwise keeps these request settings; an offline request match does not certify live endpoint support.

## Goals / Non-Goals

Match the pinned call-level controls and reasoning replay. Keep context editing and system-message options separate. This does not introduce new provider namespaces, define Gateway-specific admission policy, or change response processing.

## Decisions

- Decode the typed controls through the existing `anthropic` option namespace, also used by raw provider options. Use optional pointers to distinguish unset fields from explicit false and empty user IDs.
- Use native SDK fields for global cache control, metadata, speed, tier, geography and adaptive thinking. Use a native parameter override only for binding without a mode, since the SDK has no corresponding union variant.
- Global cache control is independent of block markers. Fast speed, updates display and block binding each add their own beta via the request's existing deduplicating mechanism. A non-Anthropic tier on the direct adapter warns and is omitted; Vertex matches upstream forwarding.
- Suppress reasoning at assistant part conversion, not through the thinking request setting. Anthropic only accepts authenticated reasoning blocks from its own earlier output; never turn unsigned reasoning into a thinking block.
- Trim resulting prefills even when later source messages in the final assistant block emit nothing. The pinned converter can leave whitespace in this case, but Anthropic rejects trailing whitespace in prefills. Cache markers still follow source-message boundaries.
- Prove direct conversion against the registered npm package with synthetic caller inputs and a stubbed reply. Cover actual generate and stream request paths offline, including the Vertex transport transformation. No provider inputs are recorded or changed.
