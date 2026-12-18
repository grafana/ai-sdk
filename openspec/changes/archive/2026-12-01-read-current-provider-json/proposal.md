## Why

Local provider-domain readers still contain branches for older Go JSON that neither the current Go writer nor the registered Vercel client emits. They widen the supported contract without a verified consumer.

## What Changes

- Read canonical LanguageModelV4 provider JSON without the obsolete Go aliases.
- Retain current file selections, tool input representations, field presence and active-payload validation.
- Document the breaking change for older stored JSON. Do not change current encoders or ProviderWire V4 and UI SSE transport contracts.

## Capabilities

### Modified Capabilities

- `provider-wire`: Keep local provider JSON independent of strict ProviderWire V4.
- `provider-file-data-selection`: Decode tagged file data and retain checks for conflicting active variants.
- `v4-tool-result-alignment`: Remove obsolete file-discriminator read promises.
- `typed-string-enums`: Keep existing Go constants and canonical writes without promising their JSON reads.

## Impact

Local callers decoding old persisted provider values can see decode errors or fields dropped. No migration mode is introduced.
