# Stream text lifecycle delta

## MODIFIED Requirements

### Requirement: Provider stream terminal recognition

StreamText SHALL consume established provider parts in order. An error event alone SHALL NOT stop reads; it SHALL prevent misclassifying closure as a missing terminal signal. Part processing failures may end the read. A finish can complete the model call. Closure without finish or error SHALL remain incomplete.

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

An observed error SHALL set the step's unified finish reason to `error` without clearing a prior raw reason. A subsequent finish SHALL set both projected reasons, even if its failure disposition does not recover the call. Recorded results and stream projections SHALL agree. An error followed by a valid recovered finish SHALL NOT invalidate the completed step.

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

### Requirement: Cancellation skips the finish callback

Matching upstream, which skips `onEnd` when aborted, cancellation SHALL call OnAbort with the completed steps and SHALL NOT call OnFinish, even when earlier steps completed. The StreamTextResult SHALL still retain those steps, their all-step projection and their total usage.

#### Scenario: Cancellation during step startup

- **WHEN** `PrepareStep` or provider `DoStream` returns an error and the operation context is canceled
- **THEN** `StreamText` SHALL emit `StreamAbort` with the context cancellation cause and call `OnAbort` once
- **AND** it SHALL NOT emit `StreamError` or `StreamFinish`, or call `OnError` or `OnFinish`
- **AND** `GenerateText` SHALL return a nil result and the error from `PrepareStep` or from the existing `DoStream` retry path, even if the abort chunk contains a different context cause

#### Scenario: Cancellation after a completed step

- **WHEN** the context is canceled while a later step's provider stream is being read
- **THEN** OnAbort SHALL receive the completed steps and OnFinish SHALL NOT be called
- **AND** result accessors SHALL project the completed steps and TotalUsage SHALL aggregate their usage

### Requirement: Tool execution requires an allowed finish

Local executable tools SHALL dispatch only after stop/tool-calls without an effective tool-choice violation or an unresolved stream failure. Existing provider events SHALL stay visible. Completed semantic failures and failed steps with an unresolved or fatal stream error SHALL bypass new local approval/execution and SHALL NOT continue. Other continuation SHALL require matching result/denial for every client call.

#### Scenario: Recovered calls follow a malformed provider event
- **WHEN** malformed provider data and otherwise valid, non-withheld tool calls result in an error finish without a completed tool-choice violation
- **THEN** the calls remain visible without invoking executable callbacks
- **AND** no subsequent model request occurs

#### Scenario: Approval observations precede dispatch eligibility
- **WHEN** a disallowed finish contains non-withheld calls requiring approval or automatic decisions without an unresolved or fatal stream error or a completed tool-choice violation
- **THEN** approval requests and decisions remain observable
- **AND** approved calls are not executed under that finish
- **AND** matching denials may satisfy continuation without executing a tool, subject to other finish restrictions

#### Scenario: Allowed finishes execute normally
- **WHEN** a step finishes with stop or tool-calls, satisfies its applicable tool choice, has no unresolved or fatal stream error, and contains eligible local calls
- **THEN** callbacks execute and matching results may permit the next step

#### Scenario: Choice violation bypasses local processing
- **WHEN** a completed response violates effective required or named choice
- **THEN** no new local approval processing or executable callback SHALL run for that step
- **AND** the received tool calls SHALL remain visible
- **AND** no subsequent model request SHALL start

#### Scenario: Failed stream cannot continue even with resolved calls
- **WHEN** an unresolved stream error is followed by a failed finish, all visible client calls already have matching results or denials, and stop conditions would permit another step
- **THEN** already observed calls and results SHALL remain visible
- **AND** no new local approval, executable callback, or subsequent model request SHALL occur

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

Each error event SHALL be delivered in order to stream consumers and error callbacks. Only errors that leave the call failed SHALL populate the invocation error. A valid recovery clears pending event errors. Neither mapped finish reason nor retryability SHALL recover an outstanding error after a reported fatal processing failure or native failed finish.

#### Scenario: Recoverable event followed by more text and normal finish
- **WHEN** an established call emits text, a recoverable error, more text, and a successful finish
- **THEN** `StreamText` SHALL retain the text and notify consumers of the error once, without a non-nil `Err()` if the invocation succeeds
- **AND** `GenerateText` and `ToolLoopAgent.Generate` SHALL return the collected result under the same conditions

#### Scenario: Recovered model call still validates choice
- **WHEN** a recoverable provider event is followed by a normal finish that fails an enforced tool choice
- **THEN** the invocation SHALL fail with the completed choice violation, not the earlier event
- **AND** no tool or subsequent model call SHALL execute

#### Scenario: Failed call with visible provider errors and usage
- **WHEN** a pending provider error is followed by a failed native finish, an error or interrupted finish, or closure without recovery
- **THEN** the invocation SHALL retain visible output and any reported finish reason, usage and metadata, including `length` on a native failed response
- **AND** `Err()` and the collecting APIs SHALL return the first pending error, not an earlier recovered event's error
- **AND** previously notified provider errors SHALL NOT be emitted a second time on finalization

#### Scenario: A cleanup finish does not clear a confirmed native failure
- **WHEN** a pending error is followed by a native failed finish and then a regular finish
- **THEN** the final projection SHALL retain the later finish reason, but the invocation error SHALL remain the error associated with the native failed finish
- **AND** no new local approvals, tool executions, or model calls SHALL occur

#### Scenario: Native failed finish is not itself a new error event
- **WHEN** a native failed finish has no accompanying error event, no outstanding earlier error, and no fatal processing failure
- **THEN** this recovery policy SHALL NOT synthesize an invocation error or change the existing finish-only outcome

#### Scenario: Recovery clears the pending error window
- **WHEN** the stream emits an error, a valid finish, then a different error and closes
- **THEN** the invocation SHALL fail with the second error and still notify consumers of both in arrival order

#### Scenario: Fatal local failure cannot recover through a cleanup finish
- **WHEN** a pending provider error is followed by a reported fatal local processing error, then a finish
- **THEN** `Err()` and the collecting APIs SHALL return the fatal error preserving its cause, and SHALL NOT authorize tool dispatch or another model call
- **AND** a later local part conversion error SHALL NOT replace that fatal result

#### Scenario: Cancellation precedes recovery
- **WHEN** a pending error was reported and the caller cancels before the stream can recover
- **THEN** the stream SHALL follow abort handling without converting the observed event into `Err()` or replaying its notification
- **AND** the collecting APIs SHALL return the abort cause without a result

#### Scenario: Retry eligibility after handoff does not replay
- **WHEN** a selected provider stream carries an observed retryable error event
- **THEN** default StreamText and fallback SHALL NOT replay the attempt or switch candidates, and SHALL NOT duplicate output or tool effects
