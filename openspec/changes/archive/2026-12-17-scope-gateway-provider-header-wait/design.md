# Design

## Context

A controlled Anthropic Messages request delayed provider response headers by
12 seconds. The shared model transport returned the existing HTTP 504
`timeout_error` after 10 seconds, even with a 30-second inference budget.

## Goals / Non-Goals

Let unary generation wait for headers within the existing execution deadline,
while retaining the early timeout for each streaming attempt. Do not change
the execution budget, fallback rules, response body policy, or probe transport.

## Decisions

Mark the context at the Gateway's shared model composition boundary on
`DoGenerate`, beneath request extensions and observers. All configured and
BYOK candidates and their fallbacks receive that context. Reuse one hardened
HTTP client; its round tripper selects a transport without
`ResponseHeaderTimeout` only for marked unary requests. Keep the existing
transport for streaming and unmarked requests, including Vertex token
exchanges. Discovery and health checks keep their separate probe transport.

Create distinct pools for unary and streaming requests, with HTTP/1-only
variants for signed Bedrock Converse and Mantle. Keep Bedrock request matching
and replay prevention and share redirect and decoded body policy across the
pools. Separate clients passed through the provider constructors would require
selecting the client inside each native adapter. Inferring mode from an HTTP
header, path or body would be unreliable across providers.

Anthropic's unary SDK timeout still derives from the execution context
deadline, including for large token budgets. The registered upstream AI SDK
does not define this Go Gateway transport policy; no provider mapping,
SDK-provider contract or conformance fixture changes.

## Risks / Trade-offs

Each mode has its own connection pool and per-pool limits, so mixed workloads
can maintain more connections to a provider. The execution deadline is
unchanged and still covers selection, all fallback attempts and body reads.
