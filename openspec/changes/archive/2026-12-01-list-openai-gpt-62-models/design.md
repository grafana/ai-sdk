## Context

Registered baseline: `@ai-sdk/openai@4.0.125`, Vercel commit `0411a13df36b20bf6c67c82c1056e99d0e48257b`. `openai-model-catalog.ts` lines 163–200 lists both models with flex false, priority true, low through max reasoning, configuration updates and async tools. `openai-language-model-capabilities.test.ts` lines 149–164 pins the same capabilities; the Responses reasoning test list includes both IDs. This supersedes #907's historical 4.0.122 flex expectation. #974 explicitly assigns these two rows to #907.

## Decisions

Keep existing family parsing and add an exact-ID flex exception for these two entries. All remaining represented capability flags already match. Reuse service-tier filtering and warning behavior; add request assertions for omitted flex and preserved priority, plus portable none-to-low mapping with its compatibility warning. Do not adopt the broader catalog rewrite owned by #974.

## Evidence and limits

Provider implementation layer, currently mixed in `test/conformance/PARITY.md`. Focused synthetic request tests prove local conversion, not live provider acceptance. No existing recorded or imported provider fixture uses either model. The declared `astra-model-catalog` gap remains: exhaustive catalog parity and live GPT-6 recording are not claimed. No fixture inputs are invented or regenerated. Run the pinned parity suite to check existing request snapshots.

## Risks

Exact-ID overrides are deliberately narrow; generic and dated-snapshot catalog matching remains #974's scope. Mantle retains its endpoint-specific overrides. Existing service-tier warning wording is retained rather than expanded in this package.
