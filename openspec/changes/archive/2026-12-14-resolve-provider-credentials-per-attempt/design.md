# Design

## Context

The registered upstream (`768cd3ac`) resolves OpenAI and Compatible API keys and Anthropic bearer tokens in request header suppliers, and Bedrock API keys in its authenticated fetch. The Go call sites split between direct HTTP adapters and SDK-backed adapters whose middleware runs inside their retry loops.

## Goals / Non-Goals

Resolve each explicit source once per attempt, including core and native SDK retries. Preserve request context, static authentication, response mapping, and ordinary header composition. Do not change Gateway configuration, SDK dependencies, ambient authentication policy, or workflow serialization.

## Decisions

- Use context-aware Go callbacks: options on Compatible and Bedrock Converse, separate dynamic constructors on native OpenAI and direct Anthropic. Constructors with alternate authentication avoid ambiguous simultaneous static and dynamic credentials and do not affect preconfigured clients or Vertex.
- Resolve immediately before direct HTTP calls or in SDK per-attempt middleware. On SDK resolution failure, stop that call's attempt loop without interrupting another call or substituting a fake HTTP response. Preserve the callback cause in a non-retryable error with a fixed public message, even if the caller cancels during resolution. This protects local credential failures; it is not a new redaction policy for provider-response diagnostics.
- Give the explicit callback precedence over conflicting Authorization headers on all four dynamic paths, intentionally stricter than the pinned TypeScript providers that allow header overrides. Keep ordinary headers unchanged. In direct Anthropic bearer mode set authorization before SDK federation middleware, remove `X-Api-Key`, keep environment defaults disabled, and add no implicit OAuth beta. In Bedrock, explicit SigV4-only mode still wins.
- Use synthetic HTTP tests for credentials and retry boundaries: existing snapshots do not capture secrets or recreate callback lifetimes. Do not change recorded inputs. Compare outcomes with the pinned auth tests. No frontend wire behavior changes.

## Risks / Trade-offs

Callbacks may run concurrently and must honor call cancellation. A configured source returning only whitespace is rejected, even for providers where upstream would send no authentication or an empty bearer value: the Go SDK fails closed instead of silently changing authentication. Bedrock trims a resolved bearer token, as upstream does. Existing static credentials are untouched.
