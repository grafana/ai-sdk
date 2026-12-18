# Spec Delta

## ADDED Requirements

### Requirement: Transforms control error notifications independently of confirmed failures

Invalid invocation configuration, a completed tool-choice violation, or a confirmed fatal or native provider failure SHALL retain its original result error even if a transform filters or rewrites the notification. A graceful stop SHALL NOT discard an already confirmed failure or force the incomplete step to be recorded.

#### Scenario: A transform filters a completed tool-choice violation

- **WHEN** a completed step violates tool choice and its error notification is filtered
- **THEN** the result still reports the original tool-choice violation and no tool or continuation starts

#### Scenario: A transform stops after a confirmed provider failure

- **WHEN** a transform stops before the step is recorded after a fatal error or a native failed finish confirms the error
- **THEN** the result retains the confirmed failure but does not synthesize a step or finish

#### Scenario: A transform filters an invalid tool configuration

- **WHEN** invocation tool routes or execution options are invalid and a transform drops the notification
- **THEN** no model call starts and the result reports the configuration error

### Requirement: Retained setup errors keep their origin

A provider setup or per-step validation error SHALL be retained as a result failure only if its own emitted error or a wrapper of it survives transformation. A buffered event from an earlier recovered step SHALL NOT be substituted for a later setup failure.

#### Scenario: A buffered recovered error is emitted during setup error handling

- **WHEN** a continuation setup fails, a transform filters that setup error and emits a buffered error from a recovered earlier step
- **THEN** the buffered error remains an observation and does not fail the collected result
