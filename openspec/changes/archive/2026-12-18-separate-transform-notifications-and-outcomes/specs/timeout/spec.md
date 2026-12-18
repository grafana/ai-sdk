# Spec Delta

## ADDED Requirements

### Requirement: Transformed streams measure model-output time while waiting for the provider

For an opted-in transform chain, first-output and inter-output timers SHALL count time spent waiting for provider parts, not time spent processing them downstream. Waiting SHALL resume with the remaining budget unless semantic output refreshes it. Caller, total, step, and tool deadlines SHALL retain their existing scopes.

#### Scenario: A queued finish waits behind a slow transform

- **WHEN** a hook paces a text delta for longer than the chunk budget while the provider finish is ready
- **THEN** the transform SHALL retain the text, finish reason, and usage without a model-output timeout

#### Scenario: A provider stalls after the transform returns

- **WHEN** provider intake resumes but semantic output does not arrive before the remaining wait budget expires
- **THEN** the model-output timeout SHALL still cancel the operation
- **AND** metadata and keep-alives SHALL NOT refresh that budget
