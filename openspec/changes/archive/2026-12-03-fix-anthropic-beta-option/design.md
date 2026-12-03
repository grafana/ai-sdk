## Decision

Use one canonical field and ordinary Go JSON decoding. The registered `@ai-sdk/anthropic@4.0.111`, commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`, declares `anthropicBeta` in `anthropic-language-model-options.ts:433` and merges it into a Set at `anthropic-language-model.ts:1438-1444`. Its test at line 10998 verifies the outgoing header.

An alias would preserve an upstream-incompatible raw option and require precedence rules. Issue #1036 explicitly permits removing compatibility; the minimal canonical rename avoids that extension. Existing derived beta and header merging remain unchanged. This corrects an implementation bug, with the Go exported-name change being a source-breaking adaptation.

## Evidence

Regenerate the existing pinned text fixture with canonical options, duplicates and a legacy key, without modifying its provider input. Capture synthetic generate/stream requests for direct Anthropic and Vertex, and exercise Foundry and the ProviderWire boundary. These local tests establish request conversion, not live provider acceptance of arbitrary beta flags.

## Migration

Go callers change `AnthropicOptions{Betas: flags}` to `AnthropicOptions{AnthropicBeta: flags}`. Raw/ProviderWire callers change `providerOptions.anthropic.betas` to `providerOptions.anthropic.anthropicBeta`. Keeping a legacy key alongside the canonical key does not contribute additional flags. SDK request structs still use their existing internal `Betas` field.
