## Reference and boundaries

The registered baseline is Vercel commit `0411a13df36b20bf6c67c82c1056e99d0e48257b` (`ai@7.0.183`, `@ai-sdk/anthropic@4.0.110`, `@ai-sdk/openai@4.0.125`). The published Anthropic converter emits scalar text for text and serialized JSON results and preserves block lists for content results. The OpenAI Responses converter emits a string for a scalar function result and items for a content result. Pinned replay shows that earlier generation stored decoded objects in place of these strings.

## Decisions

Decode exactly one document and keep literal strings, ordered arrays and decoded fields. Snapshots written by TypeScript may still order object keys and provider tool declarations for stable expectations. Go compares on a separate projection, not by modifying captured or loaded bodies.

Sort recognized tool declarations only on the supported provider request envelopes; preserve the order of Anthropic declarations that carry a cache breakpoint and of the nested tools in an OpenAI namespace. For Anthropic, recognize custom declarations by their object input schema and omitted type, and hosted declarations by the pinned kinds exercised in multi-tool replays. A list with an unknown declaration or duplicate wire name keeps its order regardless of tool type/version. On Anthropic Messages, exactly one bare text block represents the same text as the scalar shorthand documented in the [Anthropic API](https://platform.claude.com/docs/en/agents-and-tools/tool-use/handle-tool-calls). A block with other fields is not shorthand. Preserve the existing null/absent age accommodation only for hosted web search result blocks, consistent with the pinned nullish age schema and recorded continuation.

A string is not proof of JSON no matter how it parses. Go may discount object member order within Anthropic tool text or OpenAI Responses function output only if that request's typed prompt has a unique client JSON result for the call and it carries the same JSON object as both strings. Association requires one captured request during the provider dispatch. OpenAI parallel tool continuations may rewrite child IDs to a parent ID. If a prompt result contains the exact `parallelToolCall` field, or decoding its options in either accepted Responses namespace (`openai` or `azure`) fails, compare serialized results in that request without the JSON formatting exception. No fixture flags, content sniffing as provenance, or generic conversion of wire values.

The ProviderWire integration's read-only comparison of native requests uses the same exact Anthropic shorthand in TypeScript. It does not ignore JSON formatting because that test does not inspect a typed prompt at dispatch. Synthetic mismatch tests exercise comparison and writer fidelity independently.

## Non-goals

No new provider support, runtime serializer changes, fixture-input edits, duplicate-member policy changes, or changes to native JavaScript number representation.
