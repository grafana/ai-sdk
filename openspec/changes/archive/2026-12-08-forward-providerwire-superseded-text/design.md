## Reference

At the registered upstream commit [`768cd3ac`](https://github.com/vercel/ai/tree/768cd3ac4d4940cfe989a32d48dd3701d2ab835e) (`ai@7.1.1`, `@ai-sdk/amazon-bedrock@5.0.155`, `@ai-sdk/gateway@4.0.163`), the Bedrock stream converter opens a text block on a content-block start or a first text delta and ends it only on a content-block stop. Its own snapshots for `amazon-bedrock-json-tool.2` and `.3`, `json-with-tool.1` and `json-with-tools.1` assert a text start for a new index while the previous text block is still open. The Go Bedrock provider emits the same parts. `@ai-sdk/gateway` forwards the parts without balancing blocks. Those four imported mock streams are byte-identical to the fixtures at that commit and omit the content-block stop for their text blocks. Recorded Bedrock streams in this repository never overlap. No claim is made about live Bedrock output.

## Decision

Treat a later text start as retiring the open block, only for adapters that can carry it. The validator keeps one active text block. A start with an unused ID while one is active makes the new block active and leaves the older ID reserved for the segment. That ID accepts no further delta or end, so a provider cannot interleave blocks. The newest block still has to end before a finish or response metadata, which keeps the existing finish and segment rules intact, and an interrupted finish still discards the active block.

ProviderWire opts in beside its interrupted-finish opt-in. The runtime and extension pipeline read the same per-call policy, each with its own validator state. The default stays strict, so Chat Completions and Messages, which cannot represent a retired block, keep their invalid-output classification and extension observers see the same outcome as the adapter.

Rejected alternatives:

- Concurrent text blocks with interleaved deltas and open blocks tolerated at finish: wider than any evidence, and it would turn the existing rejection of a finish with open text into an allowance.
- Shared behavior for every ingress: Chat Completions deltas carry no block ID and Messages blocks are sequential.
- Synthesizing a text end in the Gateway or in the Bedrock provider: it changes the provider parts against the pinned oracle and claims a block completed that the provider never ended.
- Keying the policy on the provider: the policy belongs to a call, validation is provider-agnostic, and a fallback chain commits to one candidate's stream.

The policy covers every provider and fallback candidate behind ProviderWire, and no ingress other than ProviderWire. A provider that forgets a text end, which used to end the stream with an internal error, is now forwarded with that block unended when a new text start follows. An unended block before a finish or response metadata is still rejected.

A late delta or end for a retired block is rejected, although the direct Bedrock converter would forward a delta for an index it never stopped. No imported or recorded stream contains that sequence; the Gateway keeps its one-active-block model rather than admit interleaved blocks. Client middleware that holds a text start or buffered text until its end, such as extract-reasoning and extract-json, behaves for a retired block as it does on the direct stream.

The provider-part comparisons cover the Go and TypeScript clients. The TypeScript client also assembles the four fixtures' UI chunks identically to the direct provider; the Go client's UI assembly for them is not compared here.

## Evidence

Replay the four unchanged `expected-provider-parts.jsonl` sequences through the production handler and, through a native Bedrock event-stream fake, through both public Gateway clients, comparing parts and native requests with the unchanged expectations. Cover the validator rules, the extension pipeline and both native adapters with synthetic parts, including retired-ID deltas and ends, reused IDs, an open newest block at finish and metadata, and unaffected reasoning and tool rules. The fixtures remain unmodified.
