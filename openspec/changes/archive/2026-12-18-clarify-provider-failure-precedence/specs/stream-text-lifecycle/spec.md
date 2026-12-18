# Spec Delta

## ADDED Requirements

### Requirement: Provider and part-processing failures follow outcome precedence

A step SHALL select its failure in this order: locked provider error, first fatal stream error, first native failed finish associated with a pending error, then the first pending error of the unrecovered window. A local part-processing error after an unrecovered finish SHALL lock its pending error if no lock, fatal, or native failure is already present. Without any of those failure conditions, a local part-processing error SHALL fail the step immediately.

#### Scenario: A processing error locks the pending failure before a later fatal error

- **WHEN** a finish leaves a provider error pending, a local part-processing error occurs, and a later fatal stream error arrives
- **THEN** `Err()` SHALL retain the locked provider error
- **AND** subsequent fatal, native, and processing failures SHALL remain observable without replacing it
- **AND** a later recovering finish SHALL NOT clear the locked error or allow tool execution or continuation

#### Scenario: A fatal failure arrives before the pending failure is locked

- **WHEN** a finish leaves a provider error pending and a fatal stream error arrives before any processing error locks it
- **THEN** `Err()` SHALL return the fatal stream error

#### Scenario: A fatal error follows a native failed finish

- **WHEN** a native failed finish confirms a provider error without an earlier lock and a fatal stream error then arrives
- **THEN** `Err()` SHALL return the fatal stream error rather than the error associated with the native failed finish

#### Scenario: A local part-processing error occurs with nothing pending

- **WHEN** a local part-processing error occurs without a pending error or an earlier confirmed failure
- **THEN** `Err()` SHALL return the processing error without reading a later provider failure

#### Scenario: A pending provider error has not reached a finish

- **WHEN** a provider error is still pending before an unrecovered finish and a local part-processing error occurs, with no earlier confirmed failure
- **THEN** `Err()` SHALL return the processing error immediately rather than the pending provider error
