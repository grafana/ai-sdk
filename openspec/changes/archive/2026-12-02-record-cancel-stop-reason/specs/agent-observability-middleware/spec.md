# Spec Delta

## MODIFIED Requirements

### Requirement: Recording cancellation precedence and producer ownership

The recording goroutine SHALL select on `ctx.Done()` to avoid blocking on consumer disconnect. Cancellation before observed upstream completion and before any observed `PartFinish` SHALL be the call error, taking precedence over an earlier `PartError`, unless the cancellation stop-reason classifier names it. The middleware SHALL NOT start an unbounded detached drain if the provider ignores cancellation; provider producers SHALL be responsible for honoring the call context.

#### Scenario: Cancellation supersedes an earlier stream error
- **WHEN** a stream emits `PartError` and the context cancels before observed upstream completion and before any `PartFinish`
- **THEN** recording SHALL use cancellation as the call error
- **AND** the recording goroutine SHALL avoid blocked downstream sends without starting an unbounded detached drain

#### Scenario: Cancellation after a finish is not the call error
- **WHEN** the context cancels after a `PartFinish` was observed
- **THEN** recording SHALL NOT use cancellation as the call error
- **AND** the latest `PartError` observed, if any, SHALL remain the call error
- **AND** the recording goroutine SHALL still avoid blocked downstream sends without starting an unbounded detached drain

## ADDED Requirements

### Requirement: Consumer-classified cancellation stop reason
Recording options SHALL offer an optional classifier that maps `context.Cause` of an ended request context to a stop reason. Recording SHALL consult it only where cancellation would otherwise be the call error, or when a stream open or generate call fails with the context's cancellation error. A non-empty result SHALL record that stop reason, and the cancellation SHALL NOT be the call error. A nil classifier, an empty result or a panic SHALL keep the call error.

#### Scenario: Classified stream cancellation
- **GIVEN** a classifier that returns `cancelled` for a cause
- **WHEN** the context is canceled with that cause after a stream emitted text and before any `PartFinish`
- **THEN** the generation SHALL carry stop reason `cancelled`, the text observed so far and no call error
- **AND** its span status SHALL NOT be an error

#### Scenario: Classified cancellation after a provider error
- **WHEN** a stream emits a `PartError`, then the context is canceled with a classified cause before any `PartFinish`
- **THEN** the generation SHALL carry the classified stop reason and that provider error as its call error

#### Scenario: Provider errors caused by the cancellation
- **WHEN** the context is canceled with a classified cause and the stream then emits a `PartError`, such as a read on a response body the provider closed
- **THEN** the generation SHALL carry the classified stop reason and no call error

#### Scenario: Unclassified cancellation stays an error
- **WHEN** the classifier returns an empty string, panics or is nil
- **THEN** the generation SHALL carry the cancellation as its call error and no stop reason

#### Scenario: Classified cancellation before a stream opens or a generate result
- **GIVEN** a classifier that returns `cancelled` for a cause
- **WHEN** the context is canceled with that cause and the stream open or generate call fails with the context's cancellation error
- **THEN** the generation SHALL carry stop reason `cancelled` and no call error
- **AND** the original error SHALL be returned to the caller unchanged

#### Scenario: Other errors ignore the classifier
- **WHEN** a generate call fails while its context is still live, or fails with an error other than the cancellation after the context ended
- **THEN** the error SHALL be the call error

#### Scenario: Cancellation after a finish
- **WHEN** the context is canceled after a `PartFinish` was observed
- **THEN** the classifier SHALL NOT be consulted and recording SHALL follow "Context end after a finish records the finished segments"
