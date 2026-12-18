## Why

The native OpenAI advisory catalog omits `gpt-6.2-astra` and `gpt-6.2-sol`. Its family-derived flex capability also differs from the registered `@ai-sdk/openai@4.0.125` baseline: both models disable flex. Issue #907 predates that change; #974 explicitly reserves these two rows for #907.

## What Changes

- Add both exact native model IDs to `ModelIDs()`.
- Disable flex for those exact IDs while retaining their existing reasoning, configuration-update, async-tool and priority capabilities.
- Pin model capabilities, portable reasoning mapping and service-tier request behavior in focused tests.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: native GPT-6.2 advisory IDs and service-tier behavior.

## Impact

Only native OpenAI Responses model metadata and its existing request gate change. No dependencies or fixture inputs change.

## Non-goals

No Chat provider, Gateway IDs, Mantle capability expansion, baseline upgrade, or general catalog rewrite. Issue #974 retains ownership of broader catalog and dated-snapshot alignment.
