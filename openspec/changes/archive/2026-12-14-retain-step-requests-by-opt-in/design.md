# Design

## Context

The registered `ai@7.1.1` / provider `4.0.40` baseline (`768cd3ac`) independently defaults request bodies and model messages off. The streaming and generate request tests, including the TypeScript deprecated aliases, and the Agent setting are unchanged from `71aa4dd0`. Upstream retains messages after step preparation but before provider prompt conversion. It constructs separate model-message copies for the step-start event and recorded step.

## Goals / Non-Goals

Provide the same opt-in behavior in the core result projection. Do not change provider request conversion, provider metadata types, transport capture, or frontend wire behavior. A single-consumer mode for other retained stream output is a separate concern.

## Decisions

- Use a shared `WithInclude(Include{…})` option, inherited by direct calls and Agent settings. An explicit per-call option replaces the reusable setting, including a zero-value option to clear both fields. Keep the existing stream-only `WithIncludeRawChunks` behavior; do not introduce a deprecated alias that never existed in Go.
- Project provider request-body metadata and effective step messages into a core `RequestMetadata` type. Keeping metadata on the provider result alone would either bind request-message retention to provider support or put core model-message snapshots on the provider V4 contract. An omitted field is represented by its Go zero value. A start-step event has no request pointer when neither field is available.
- Snapshot the model messages after preparation and tool-caller message insertion, before provider-only normalization and middleware. Go represents instructions as system-role messages at this stage, so the snapshot can include them; upstream carries instructions separately. Copy the source message and content containers, Go-owned payloads, and raw options; share non-raw typed provider options as immutable values. Unlike upstream's separate copies, Go shares one read-only snapshot across the start event and the recorded step to avoid doubling retained attachment bytes.
- Apply projection without clearing or modifying provider results: middleware must keep seeing native request evidence. The provider request body remains opaque; opted-in access exposes the provider's representation, not a reconstruction.
- Go `GenerateText` and `Agent.Generate` collect `DoStream`, whose V4 response exposes headers, not a full response body. Keep the stream-based behavior and do not advertise a response-body opt-in until the SDK can supply one. Neither collecting raw events nor issuing another provider call can recover the exact unary response. This is the existing `generate-text-collects-stream` deviation, not a new provider contract.

## Risks / Trade-offs

Request evidence may contain sensitive data and inline attachments. The migration guide shows how to re-enable only the evidence an application needs. Provider request snapshots and UI chunk fixtures do not capture this result projection; focused Go tests verify the default and opt-ins, with existing transport assertions kept as opt-in checks.
