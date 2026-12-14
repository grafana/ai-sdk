# Stream text lifecycle delta

## MODIFIED Requirements

### Requirement: Provider stream terminal recognition

StreamText SHALL consume established provider parts in order until closure or cancellation. An error event alone SHALL NOT stop reads; it SHALL prevent misclassifying closure as a missing terminal signal. A finish can complete the model call. Closure without finish or error SHALL remain incomplete.

#### Scenario: Provider finish completes a step
- **WHEN** a provider stream emits a finish part and closes with no tool-choice violation
- **THEN** `StreamText` records the step and emits the normal step and stream completion parts

#### Scenario: Provider error is terminal
- **WHEN** a provider stream emits an error part and then closes without a finish part
- **THEN** `StreamText` surfaces the provider error and retains visible output
- **AND** it does not replace the error with a premature-closure or missing-required-call error or dispatch local tools

#### Scenario: Provider finish permits semantic failure with retained completion
- **WHEN** a provider finish completes a response violating its effective tool choice
- **THEN** the completed model call SHALL be retained and finalized as a semantic failure, not discarded as an unfinished or ordinary processing-error step

### Requirement: Step finish reason follows the last terminal part

An observed provider error SHALL set the step's unified finish reason to `error` without clearing a prior raw reason. A subsequent finish SHALL set both reasons, unless a fatal local stream failure invalidated completion. Recorded results and stream projections SHALL agree. A recovered error SHALL NOT invalidate an otherwise successful completed step.

#### Scenario: Error after a finish
- **WHEN** a provider stream emits text, a finish with reason `stop` and raw reason `end_turn`, then an error, and closes
- **THEN** the step finish reason SHALL be `error` with raw reason `end_turn`
- **AND** the UI finish chunk SHALL report `error`
- **AND** the text SHALL be retained and the error surfaced

#### Scenario: Finish after an error after a finish
- **WHEN** a provider stream emits a finish, a recoverable event error and then another finish with reason `stop`
- **THEN** the step finish reason SHALL be the last finish's reason, with the observed error still visible on the full stream

#### Scenario: Finish after an error
- **WHEN** a provider stream emits a recoverable event error and then a valid finish with reason `stop`
- **THEN** the step finish reason SHALL be `stop`, with that finish's usage and metadata

### Requirement: Completed tool-choice failures retain model-call data

Completed choice violations SHALL retain usage, raw finish, response/provider metadata, warnings and content other than tool events withheld under none, set unified step finish to error, build normal content/response projections, emit finish-step and record the failed completed step before terminal finalization. Last-step/response/provider-metadata accessors SHALL reflect it. Prior steps SHALL remain recorded; total usage SHALL include all completed calls.

#### Scenario: Required no-call failure retains completed data
- **WHEN** a required-choice call finishes with text/reasoning, usage, raw finish and response/provider metadata but no parsed tool call
- **THEN** the failed completed step and its original content SHALL be recorded with unified finish error and unchanged raw finish
- **AND** accessors, finish-step and completion callbacks SHALL retain usage and metadata
- **AND** one semantic error and a final finish with reason error and total usage SHALL be observable

#### Scenario: Violation after prior successful steps
- **WHEN** one or more steps succeeded before a completed choice violation
- **THEN** all prior steps and the failed completed step SHALL remain recorded in order
- **AND** the final total usage SHALL include every completed call
- **AND** no retry or continuation SHALL follow the failed step

#### Scenario: Resolved or provider-only calls do not permit continuation
- **WHEN** a named-choice violation contains unrelated provider-executed calls or client calls already resolved by provider results
- **THEN** the semantic failure SHALL still terminate the invocation
- **AND** no additional model call SHALL occur even when stop conditions permit more steps

#### Scenario: Generate and Agent preserve existing return contracts
- **WHEN** GenerateText or ToolLoopAgent.Generate encounters a completed tool-choice violation
- **THEN** it SHALL return nil result and the semantic error
- **AND** existing completion callbacks SHALL receive the failed completed step, retained usage/metadata and aggregate totals
- **AND** direct calls to both streaming entry points SHALL expose equivalent failure and retained data through existing results

#### Scenario: Incomplete and canceled calls are not choice violations
- **WHEN** an enforced choice is active but the stream ends without a provider finish, fails without a recovered outcome, or is canceled before completing
- **THEN** empty/partial/error/abort handling SHALL apply to the visible output
- **AND** no tool-choice semantic error SHALL replace that outcome

## ADDED Requirements

### Requirement: Observed stream errors are separate from the invocation result

Each error event SHALL be delivered in order to stream consumers and error callbacks. Only errors that leave the call failed SHALL populate the invocation error. An unresolved error or fatal failure SHALL prevent local tool execution and subsequent model steps; a recovered, valid finish SHALL use normal tool-choice and execution rules.

#### Scenario: Recoverable event followed by more text and normal finish
- **WHEN** an established call emits text, a recoverable error, more text, and a successful finish
- **THEN** `StreamText` SHALL retain the text and notify consumers of the error once, without a non-nil `Err()` if the invocation succeeds
- **AND** `GenerateText` and `ToolLoopAgent.Generate` SHALL return the collected result under the same conditions

#### Scenario: Recovered model call still validates choice
- **WHEN** a recoverable provider event is followed by a normal finish that fails an enforced tool choice
- **THEN** the invocation SHALL fail with the completed choice violation, not the earlier event
- **AND** no tool or subsequent model call SHALL execute

#### Scenario: Failed call with visible provider errors and usage
- **WHEN** a provider error is followed by an error or interrupted finish or by closure without recovery, or a fatal local stream failure occurs
- **THEN** the invocation SHALL retain visible output and any reported finish usage and metadata, and return the first error of that failed step
- **AND** a collector SHALL return nil result and the error, not an earlier recovered event's error
- **AND** previously notified provider errors SHALL NOT be emitted a second time on finalization

#### Scenario: Retry eligibility after handoff does not replay
- **WHEN** a valid provider stream carries an observed retryable error event
- **THEN** default StreamText and fallback SHALL NOT replay the attempt or switch candidates, and SHALL NOT duplicate output or tool effects
