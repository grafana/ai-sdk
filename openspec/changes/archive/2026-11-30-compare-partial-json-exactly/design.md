## Reference and decision

The registered `ai` 7.0.183 at `0411a13df36b20bf6c67c82c1056e99d0e48257b` compares `JSON.stringify` of parsed objects in the StreamText output transform. JavaScript arithmetic precision can hide distinct source decimals; order of ordinary object keys can affect the string. The Go SDK instead compares raw-JSON values structurally. Preserve its object-order insensitivity, but avoid losing exact decimal changes.

## Implementation

Decode the comparison value without converting number tokens to floating point. For each number, normalize its coefficient and decimal exponent without expanding the coefficient by the exponent's magnitude. Use the normalized structure as a comparison key only. The original snapshot, element stream progress, and final parsing are separate from this comparison.

## Validation

Replay synthetic model deltas through both public partial streams with explicit expected outcomes for each SDK. Assert exact Go bytes, text cadence and concatenation where they differ, and unchanged array element progress.
