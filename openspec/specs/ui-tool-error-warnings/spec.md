# ui-tool-error-warnings Specification

## Purpose
Report history-sensitive UI tool error redaction through an explicit, per-stream Go warning callback.
## Requirements
### Requirement: Report history-sensitive tool error redaction
ToUIMessageStream SHALL invoke an optional OnUIMessageStreamWarning callback with a provider.Warning of type other once per stream when a reasoning-start is sent after a step boundary following an application tool error whose UI text differs from the model error text. The warning SHALL identify the first mismatched tool call and explain the preserved-thinking history risk without including either error text.

#### Scenario: Later reasoning after a redacted error
- **WHEN** an application tool error is redacted in one step and reasoning is sent in a later step
- **THEN** the callback receives one warning before the reasoning-start is forwarded, even if further reasoning or errors follow

#### Scenario: Invalid or pre-step application call
- **WHEN** a redacted invalid call or an approved tool execution before the first step is followed by reasoning after start-step
- **THEN** the same warning is reported without repeating error conversion

#### Scenario: No history-sensitive mismatch
- **WHEN** error texts match, redaction is disabled, the tool is provider-executed, reasoning is suppressed, or reasoning is confined to the same or an earlier step
- **THEN** no warning is reported

### Requirement: Keep warnings local to UI conversion
UI conversion SHALL report warnings synchronously through the configured callback without changing UI chunks, model history, or generation result warnings. Without a callback it SHALL not log globally. This reporting surface is a Go adaptation of upstream global warning logging.

#### Scenario: No callback configured
- **WHEN** a stream contains a history-sensitive mismatch but no warning callback
- **THEN** normal UI chunks are emitted without global logging or additional warning chunks
