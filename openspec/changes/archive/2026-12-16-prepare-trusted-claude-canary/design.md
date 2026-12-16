## Context

The mounted Messages adapter documents a Grafana bearer at the catalog route and a separate Gateway-side provider credential. Reuse that boundary and the operator's existing credential and spend controls. The Gateway inference deadline covers one Gateway request, not a CLI session or its chargeable requests.

The registered Vercel baseline is `5d87b5fc94f9fb35bb86dd8889ae6727b85759d8` (`@ai-sdk/anthropic@4.0.119`, `ai@7.1.4`). Its Anthropic prompt converter and tests encode tool results with a matching `tool_use_id`; the pinned Claude Code harness instead provisions its own bridge and sandbox. Neither is a trusted standalone Claude Code live canary. This change uses the existing Messages continuation semantics, not that bridge, and does not change provider, adapter, SSE, UI, or replay parity.

## Decisions

- Preflight validates one local JSON proposal and prepares and removes a disposable fixture. It never authenticates, dials the endpoint, runs a CLI, checks a binary file, establishes trust, or grants live clearance.
- Use three foreground Messages exchanges: terminal Read tool call, successful matching Read continuation and Edit call, successful matching Edit continuation and completed end turn. Check the actual file after process exit. A future pinned observer must normalize these facts from actual correlated client/Gateway/native exchanges, not infer them from stdout.
- Cap one CLI invocation and zero resends/retries or fallback; require proposed bounds for all native attempts, elapsed time, and spend. The offline oracle rejects contradictory observed counters; preventative enforcement and spend verification are separate prerequisites, not simulated billing.
- Publish only allowlisted, typed facts at a future trusted evidence boundary. Keep the recorded compatibility projector unchanged. An offline check can succeed without any run being invoked.

## External Dependencies

The operator/release owner must approve the attended isolated runner, exact candidate, permitted Claude release and verification path, public catalog endpoint, one native Anthropic model, existing credential roles, an enforceable spend ceiling, and safe observation and evidence retention before any live attempt. No part of this change establishes those facts.
