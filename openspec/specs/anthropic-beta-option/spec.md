# anthropic-beta-option Specification

## Purpose

Expose the registered upstream custom-beta option consistently across Anthropic-backed transports while retaining derived flag deduplication.

## Requirements

### Requirement: Canonical custom Anthropic beta option

The shared Anthropic adapter SHALL expose `AnthropicOptions.AnthropicBeta` with JSON name `anthropicBeta`, and SHALL merge these values with derived beta flags without duplicates for generate and stream calls. Raw `betas` SHALL be ignored. Existing HTTP header merging SHALL be preserved.

#### Scenario: Canonical options reach every transport

- **WHEN** a caller supplies `anthropicBeta` through typed options or raw provider options
- **THEN** direct Anthropic and Vertex generate and stream requests SHALL contain those flags in `anthropic-beta`
- **AND** Foundry and ProviderWire SHALL preserve that behavior through the shared adapter

#### Scenario: Derived flags are deduplicated

- **WHEN** a custom flag repeats another custom or automatically derived beta
- **THEN** the outgoing header SHALL contain the flag once

#### Scenario: Legacy raw name is ignored

- **WHEN** a caller supplies only the raw key `betas`
- **THEN** it SHALL NOT enable custom flags
- **AND** when both keys are present only `anthropicBeta` SHALL contribute custom flags
