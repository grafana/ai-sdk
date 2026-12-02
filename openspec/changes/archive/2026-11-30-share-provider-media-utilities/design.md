## Design

Use one raw byte-prefix matcher and ordered signature catalog. The general detector still owns bounded decoding and ID3 handling. Bedrock decodes its existing base64 prefix locally and selects only the signatures it previously considered. Its inference set is deliberately distinct from its format maps: an inferred BMP still produces an unsupported-image error, while AVI still produces the missing-subtype error. Bedrock selects exact signature identities in the existing order; adding another general signature for the same MIME type does not opt Bedrock into it.

Use an internal ECMAScript trim function at the existing provider call sites. No shared decisions about prompt positions or empty blocks are needed: Anthropic omits exactly empty parts before prefill trimming, while Converse also tests for whitespace-only text during empty-block filtering.

## Pinned comparison

The registered Vercel source at `0411a13df36b20bf6c67c82c1056e99d0e48257b` uses native `trim()` in both adapters and provider-utils media resolution in Converse. The Go port already differs on a few edges: it recognizes a short GIF prefix, rejects AVI in inference rather than at format selection, and skips ID3 only in the general detector. It also does not infer Anthropic wildcard inline images as the pinned Anthropic adapter does. This refactor retains those pre-existing differences; it neither adopts the entire TS detector nor adds an Anthropic inference path.
