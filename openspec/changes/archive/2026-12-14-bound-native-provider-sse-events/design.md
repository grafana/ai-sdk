# Design

## Context

The native models obtain streaming HTTP responses through their vendor clients, then use the vendors' independent SSE scanners before JSON decoding and startup classification. Mantle uses the Responses model with its signing client; Vertex uses the Anthropic model with its Vertex transport. The bounded SSE reader used by the OpenAI-compatible provider provides the shared framing and accounting for these consumers.

## Goals / Non-Goals

- Match the registered upstream limits and preserve native error translation, raw JSON evidence and provider normalization.
- Keep request construction, signing, authentication, retries and ordinary error preflight. Do not redesign fallback selection or provider-agnostic stream termination.
- Do not add a public limit setting or change OpenAI-compatible, Grafana, or Bedrock Converse policy.

## Decisions

- Reuse the root bounded reader and add event-name support for Anthropic's named dispatch. Preserve data-only readers' behavior. Retained event names must also be bounded. Use the same UTF-16 unit accounting as the pinned parser (`@ai-sdk/provider-utils@5.0.88`); do not let transport chunk boundaries decide acceptance. Generate large test inputs incrementally instead of storing them as fixture files.
- Frame native response bodies with the shared reader regardless of Content-Type. Vendor scanners cannot be configured to enforce this bound, and selecting one for a mislabeled SSE response would reintroduce the old limit and unbounded aggregation. SDK request transport and typed response/error decoding stay in place. The adapter owns one response-body close, including when cancellation unblocks a read.
- Keep the startup window as a bound on lookahead, not a different frame-size policy. Inspect each current event for existing provider errors; once a legal event reaches the startup threshold, hand off that event with the prefix. The reader's limit failure is a stream error even if encountered during startup. Pinned OpenAI also classifies errors during initial lookahead; the fixed frame and byte handoff thresholds are Go-specific. Pinned Anthropic handles errors on the stream, whereas Go retains its initial error classification for retry and fallback.
- Keep the provider limits separate from output serialization. Recorded fixtures have no representative oversized event; use generated transport tests for the limits and a schema-parsed frontend case for the restored finish and message lifecycle. Existing captured inputs and expectations are unchanged.

## Risks / Trade-offs

- A newly admissible Responses event can be large even before typed decoding. Bound framing consistently, avoid unnecessary raw copies, hand decoded frames directly to the consumer, and limit each native output stage to one queued part.
- After an earlier handoff, Gateway receives a later provider failure as a stream error instead of a setup failure. Errors inspected within the existing startup window are still classified before handoff.
- Anthropic keeps its existing SSE event-name dispatch, rather than broadening native message normalization to dispatch on JSON type alone.

## Migration Plan

Callers that configured a vendor framing decoder must return standard SSE from their endpoint or adapt the response using their configured HTTP transport. No migration is required for normal provider endpoints. The provider modules are eligible to import the existing root internal package; the release workflow updates first-party requirements and publishes prerequisite tags before dependents.
