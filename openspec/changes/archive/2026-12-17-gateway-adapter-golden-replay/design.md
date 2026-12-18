## Context

The committed provider-part corpus uses the Vercel AI SDK baseline in `test/conformance/upstream.yaml` (Provider 4.0.40 and Gateway 4.0.167, repository commit `2c6308e7`). The upstream LanguageModelV4 contract defines the stream parts, usage and finish reasons; upstream's Gateway client consumes these over SSE. The three native API projections are Gateway capabilities governed by their own public API contracts and OpenSpec.

## Decisions

- Replay every call in a golden in order as independent client requests. Use a fake model to replay the read-only normalized V4 parts, respecting the request's raw-chunk opt-in; keep native provider replay and request snapshots separate.
- Check the wire-facing result through the pinned OpenAI and Anthropic Go SDKs, with independent comparators derived from the client contracts. Compare the ProviderWire stream's ordered frames against the V4 golden, apart from documented wire adaptations.
- Declare the client tools observed in the golden with permissive object schemas. This isolates response translation from strict schema and provider request conversion; those retain their existing coverage.
- Do not redefine adapter correctness to match current output. Report observed defects separately.
