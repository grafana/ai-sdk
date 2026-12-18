# Design

## Context

OpenAI-compatible and the Grafana client share the SSE framer. The Gateway HTTP transport's 16 MiB body limit applies to non-streamed responses; it does not protect a streamed event. The registered Compatible 3.0.100/provider-utils 5.0.88 reference at Vercel `768cd3ac` uses the `parseJsonEventStream` default. The prior Compatible 3.0.62 reference had no event cap. Upstream now tests near-limit events, configured smaller limits, and cancellation for both never-ending lines and multi-line events.

## Goals / Non-Goals

Retain existing data bytes, framing, partial EOF handling, and response ownership. Other providers can adopt the internal reader with their own limits and error policy. Changing the Grafana client's policy, the OpenAI Responses and Anthropic decoders, or the Gateway transport is outside this change.

## Decisions

- Use a fixed 64 × 1024 × 1024 UTF-16-unit limit in the OpenAI-compatible provider. Unlike a raw byte count, supplementary characters count twice and BMP characters once, like JavaScript string length. Keep the numeric limit configurable only in the internal reader.
- Check pending data before appending. Retain one assembled data buffer and count ignored fields without keeping their bytes. Accept exact-limit data regardless of read fragmentation. Upstream checks after processing each transport chunk: a complete oversized event can bypass the check, and an incomplete `data:` line can be charged for its field prefix. The Go reader checks the normalized event deterministically. This is a deliberate parity-preserving Go adaptation of the resource backstop.
- The reader returns a sentinel without including event content. The provider preserves it as the cause of its terminal stream decode error, marks it non-retryable, and closes the response through its usual ownership path. A parser error is not a clean end of stream: close started tool inputs for stream consumers without emitting a tool call whose input may be incomplete.

## Risks / Trade-offs

A character budget does not bound process memory to 64 MiB: UTF-8 storage, fixed read-ahead, allocation overhead, and decoded JSON require additional memory. Check the actual default in synthetic HTTP tests and use small-budget tests to cover exact boundaries, Unicode, fragmentation, and bounded reads. There is no existing recording of an oversized event; no new provider-boundary replay or live-provider parity claim is made. The mixed provider-adapter coverage status and existing compatible recordings remain unchanged.

## Migration Plan

No configuration or API migration. Compatible backends must send events within the fixed budget; they can split an oversized stream payload across multiple complete SSE events when the provider protocol allows it.
