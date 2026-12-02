# Spec Delta

## MODIFIED Requirements

### Requirement: Reasoning effort in the converted request

For generation and streaming, an explicitly supplied provider effort (including null or an empty string) SHALL override top-level reasoning. Otherwise, non-default top-level reasoning SHALL override a raw `reasoning_effort` option. With neither override, raw `reasoning_effort` SHALL survive without a warning; with no raw value the field SHALL be omitted. These rules apply before request transforms. Existing Go string options SHALL remain source compatible.

#### Scenario: Explicitly disabled reasoning

- **WHEN** a call sets top-level reasoning to `none` and does not set a provider effort override
- **THEN** the converted request SHALL contain `"reasoning_effort": "none"`

#### Scenario: Provider effort override

- **WHEN** a call sets top-level reasoning to `none` and sets provider effort to `high`
- **THEN** the converted request SHALL contain `"reasoning_effort": "high"`

#### Scenario: Provider default

- **WHEN** top-level reasoning is unset or provider default and no provider effort override or raw effort is set
- **THEN** the converted request SHALL omit `reasoning_effort`

#### Scenario: Explicit null

- **WHEN** provider effort is explicitly null and top-level reasoning is medium
- **THEN** the converted request SHALL contain `"reasoning_effort": null`

#### Scenario: Raw fallback

- **WHEN** no provider effort or top-level reasoning is set and raw `reasoning_effort` is supplied, including null
- **THEN** that raw value SHALL be sent without an unsupported warning

#### Scenario: Explicit empty string

- **WHEN** JSON provider options contain `"reasoningEffort": ""` and top-level reasoning is high
- **THEN** the converted request SHALL contain `"reasoning_effort": ""`

#### Scenario: Protected fields

- **WHEN** raw options set messages, tools, tool_choice, verbosity, stream or stream_options
- **THEN** those fields SHALL remain protected and generate unsupported warnings
