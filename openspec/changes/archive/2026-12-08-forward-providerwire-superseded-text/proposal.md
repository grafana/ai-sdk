## Why

ProviderWire replaces a direct provider's stream with a terminal internal error when a text block starts while an earlier text block with a different ID was never ended. The registered Bedrock provider emits that sequence for four imported upstream JSON-tool fixtures: it ends a text block only when a content-block stop arrives, and those mock streams carry none for their preamble blocks. Direct clients receive the preamble and the JSON text; Gateway clients lose the stream. The rule applies to any provider behind ProviderWire, not only Bedrock.

## What changes

- Let ProviderWire accept a text start with an unused ID while another text block is open. The earlier block is retired, not ended: no end is synthesized, and its ID stays reserved for the segment and takes no later delta or end.
- Keep everything else strict: the newest block must end before a finish or response metadata, and empty, duplicate and reused IDs, deltas and ends for inactive IDs, reasoning, tool and segment rules are unchanged.
- Keep Chat Completions and Messages strict, and apply the same policy to extension inspection and observation as to the adapter.
- Verify the four unchanged upstream fixtures through the real ProviderWire handler and both Gateway clients.

## Capabilities

### Modified capabilities

- `gateway-execution-runtime`: Define the superseded-text transition in the shared stream validator as an adapter opt-in, and qualify test-adapter equivalence with ProviderWire by the stream validation policy.
- `providerwire-v4-streaming-runtime`: Forward a superseded text block as emitted and keep the remaining text lifecycle strict.

## Impact

The shared validator gains a second per-call policy beside the interrupted-finish policy. ProviderWire opts in for every provider and fallback candidate behind it. Native adapter mappings, the wire schema and both clients are unchanged.

## Non-goals

Concurrent text blocks with interleaved deltas, tolerating a text block that is open at finish or response metadata, provider-keyed validation, ending blocks on a provider's behalf, changing the Bedrock provider or its pinned fixtures, and any claim about live Bedrock output.
