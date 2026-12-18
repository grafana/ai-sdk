# Proposal

## Why

GenerateText and StreamText silently accept the three deprecated Go tool-result file aliases. Applications cannot identify migration work from step warnings, unlike registered ai@7.0.186 (grafana/ai-sdk#978).

## What Changes

- Collect one deprecated warning per legacy tool-result item, in prompt order, before provider warnings for each model step.
- Normalize the existing typed file-data, file-url and file-reference aliases to canonical file content when preparing the model call; preserve caller values and canonical JSON marshaling.
- Include prompt warnings in StreamStartStep even without a provider stream-start, without multiplying warnings on retries.
- Document the current strict JSON support boundary, unsupported legacy image/ID forms and Agent default-limit warning gap. Do not introduce a warning callback or global logger.

## Capabilities

### New Capabilities

- `prompt-warnings`: Prompt conversion diagnostics on generation and streaming steps.

### Modified Capabilities

None. Canonical V4 tool-result serialization remains unchanged.

## Impact

Core prompt preparation and step warning accumulation, root regression tests, and parity support-boundary metadata. No new exported API, dependencies, provider event fixtures or UI wire fields.
