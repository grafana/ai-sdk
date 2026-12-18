## Context

The registered TypeScript baseline uses ai 7.0.183 (`0411a13df36b20bf6c67c82c1056e99d0e48257b`), Anthropic 4.0.110, and OpenAI 4.0.125. Both prepare-tools implementations validate web options with object schemas: absent keys are optional, known null/invalid types fail, and unknown keys are stripped. The OpenAI search schema projects a supplied empty filters object and ignores search-only fields on preview. Anthropic web numbers are finite numbers, not integer-only.

## Decisions

- Decode raw object members at the declared family/version boundary, preserving omission separately from false, zero, and empty collections. Use only known nested members.
- Keep Anthropic's HTTP request numeric override seam for finite numbers not expressible as an SDK integer. Keep the current tool filtering and patch indexing unchanged.
- Verify with pinned-package synthetic vectors and mocked Go transport. Do not change recorded/imported provider input or conformance comparators.
