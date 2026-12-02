## ADDED Requirements

### Requirement: Native GPT-6.2 model catalog

The native Responses advisory `ModelIDs()` list SHALL include `gpt-6.2-astra` and `gpt-6.2-sol`. Both exact IDs SHALL support reasoning efforts `low`, `medium`, `high`, `xhigh`, and `max`, developer system messages, configuration updates, async tools and priority processing. They SHALL NOT support flex processing or non-reasoning sampling parameters.

#### Scenario: Native GPT-6.2 reasoning and service tiers
- **WHEN** either exact native GPT-6.2 model receives portable reasoning `none`
- **THEN** it sends reasoning effort `low` with a compatibility warning
- **AND** a requested `flex` service tier is omitted with an unsupported `serviceTier` warning
- **AND** a requested `priority` service tier is retained without a service-tier warning

#### Scenario: Mantle remains separately verified
- **WHEN** a model ID has the `openai.` Mantle prefix
- **THEN** the native GPT-6.2 catalog entries do not enable new endpoint capabilities or add Mantle advisory IDs
