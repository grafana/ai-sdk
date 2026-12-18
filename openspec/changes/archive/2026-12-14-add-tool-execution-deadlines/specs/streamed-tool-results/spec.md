# Spec Delta

## MODIFIED Requirements

### Requirement: Streaming errors and cancellation retain completed preliminary events

A streaming tool's context SHALL inherit operation cancellation and include any configured tool deadline. A failed streaming tool SHALL emit an error rather than a final value, without stopping sibling tools. Already delivered preliminary outputs SHALL remain visible and SHALL NOT become continuation results.

#### Scenario: Error after preliminary output
- **WHEN** a tool emits one preliminary value and then returns an error
- **THEN** the stream SHALL contain that preliminary result followed by a tool error
- **AND** the error SHALL be recorded in Content and provided to the model on continuation, without adding an entry to ToolResults

#### Scenario: Cancellation during streaming
- **WHEN** the parent context is canceled while a streaming tool is yielding
- **THEN** the tool SHALL observe the canceled context
- **AND** cancellation SHALL not turn its last preliminary result into a successful final output
