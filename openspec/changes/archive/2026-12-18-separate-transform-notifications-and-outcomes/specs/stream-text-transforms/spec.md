# Spec Delta

## MODIFIED Requirements

### Requirement: Transforms control error notifications independently of confirmed failures

A transform SHALL control error notifications without replacing or erasing an authoritative invocation failure. A graceful stop SHALL NOT discard an already confirmed failure or force the incomplete step to be recorded. A transform-supplied finish SHALL NOT turn an unconfirmed provider error into a failed result.

#### Scenario: A transform filters a completed tool-choice violation

- **WHEN** a completed step violates tool choice and its error notification is filtered
- **THEN** the result still reports the original tool-choice violation and no tool or continuation starts

#### Scenario: A transform stops after a confirmed provider failure

- **WHEN** a transform stops before the step is recorded after a fatal error or a native failed finish confirms the error
- **THEN** the result retains the confirmed failure but does not synthesize a step or finish

#### Scenario: A transform filters an invalid tool configuration

- **WHEN** invocation tool routes or execution options are invalid and a transform drops the notification
- **THEN** no model call starts and the result reports the configuration error

#### Scenario: An error is observed while a transform is active

- **WHEN** a source below produces an error and a transform forwards, filters, or rewrites its notification
- **THEN** the invocation outcome SHALL follow this table

| Source | Result behavior with transforms |
| --- | --- |
| Invocation configuration or option validation | Retain the original diagnostic. |
| Pre-model prompt conversion, prompt validation, and approval resolution | Retain the original failure. |
| A local processing failure that ends a step | Retain the original failure, subject to the step's confirmed error precedence. |
| Confirmed or locked provider failure | Retain the original step outcome under stream failure precedence. |
| Completed tool-choice violation | Retain the original violation. |
| Recovered provider error | Observational only. |
| Unconfirmed pending provider error at stop | Observational only, including when a transform supplies step or stream finish parts. |
| Provider stream setup error or `PrepareStep` diagnostic | Retain it only if its own notification or a wrapper survives transformation. |

#### Scenario: Startup stops with invalid system-role conversation input

- **WHEN** a transform stops at the run-wide start and the initial conversation contains a system message without opt-in
- **THEN** the result retains the initial-history validation diagnostic
- **AND** neither model intake nor application tool-result conversion starts
