## MODIFIED Requirements

### Requirement: Chunk timeout (stall detection)
When `Chunk` is set, the timer SHALL start on the first semantic output part and reset on each subsequent semantic output part. Non-empty text, reasoning and tool-input deltas, files, reasoning files and tool calls SHALL count as semantic output unless withheld by the effective tool choice. The system SHALL abort the operation when the timer expires. This timeout SHALL only apply to `StreamText`, not `GenerateText`.

#### Scenario: Chunk timeout triggers on stall
- **WHEN** `Chunk` is set to 10s and no semantic output part arrives for 10s after the previous one
- **THEN** the system SHALL cancel the operation via context cancellation

#### Scenario: Chunk timeout resets on each part
- **WHEN** `Chunk` is set to 10s and semantic output parts arrive every 8s
- **THEN** the system SHALL NOT trigger the chunk timeout because the timer resets on each semantic part

#### Scenario: Keep-alives do not reset the timer
- **WHEN** pings arrive after the first semantic output part, but no new semantic output arrives within the chunk deadline
- **THEN** the system SHALL cancel the operation via context cancellation

#### Scenario: Chunk timeout not applied to GenerateText
- **WHEN** `Chunk` is set and `GenerateText` is called
- **THEN** the system SHALL ignore the `Chunk` timeout
