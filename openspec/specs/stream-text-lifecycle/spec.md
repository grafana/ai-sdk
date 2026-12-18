# stream-text-lifecycle Specification

## Purpose

Define `StreamText` step completion, premature provider-stream closure, partial-result retention, callback, and cancellation behavior.

## Requirements

### Requirement: Model step numbers are zero-based

Each model step SHALL use the number of previously recorded steps in the current invocation as its `StepNumber`. Preparation, step start, step finish, and tool execution callbacks for that model step SHALL use the same number. Result and stop/abort step lists SHALL retain these numbers; `OnFinish` SHALL report the final recorded step's number. `StepCountIs` SHALL compare the number of recorded steps, not their index.

#### Scenario: A tool loop advances to another model call

- **WHEN** the first model response requests a local tool and its result leads to another model call
- **THEN** the first model step and its tool callbacks report step `0`, and the next model step reports step `1`
- **AND** the first model step remains `StepTypeInitial` and the next remains `StepTypeToolResult`
- **AND** the stop condition sees one and then two recorded steps

#### Scenario: Approval from input history is resumed before the first model call

- **WHEN** an approved local tool call in the input history executes before the model
- **THEN** its Go tool start and finish callbacks SHALL report step `-1` with a zero `StepModel`, representing no model step
- **AND** the execution SHALL NOT add a recorded step, run step lifecycle callbacks, or count toward the step limit
- **AND** the result of that execution SHALL still reach the first model call, which is step `0`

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

### Requirement: Empty incomplete stream fails

Closure without terminal or model output SHALL set a result error wrapping ErrNoOutputGenerated, stating the model stream ended without a finish chunk. Stream-start/response-metadata/raw parts SHALL NOT count as model output. The step SHALL NOT be recorded; OnStepFinish/OnFinish SHALL NOT run for the incomplete step/failed invocation. Full stream SHALL emit error without synthetic successful finish.

#### Scenario: Initial step closes without output

- **WHEN** the first provider stream emits only administrative parts and closes without a terminal part
- **THEN** the result error wraps `ErrNoOutputGenerated`
- **AND** the result contains no recorded steps
- **AND** `OnStepFinish` and `OnFinish` are not called
- **AND** the full stream ends after the error part without a stream-finish part

#### Scenario: Continuation step closes without output

- **WHEN** one or more prior steps completed successfully
- **AND** a continuation provider stream emits only administrative parts and closes without a terminal part
- **THEN** the result error wraps `ErrNoOutputGenerated`
- **AND** only the prior completed steps remain recorded
- **AND** `OnStepFinish` is not called for the incomplete continuation
- **AND** `OnFinish` is not called for the failed invocation

### Requirement: Partial incomplete stream is retained

Closure without terminal after model output SHALL retain a partial step, not ErrNoOutputGenerated. Finish reason SHALL be other; normal finalization/OnStepFinish SHALL run and emit finish-step. Continuation SHALL require results/denials for every client call. Incomplete steps SHALL NOT dispatch tools; if not continued, stream finish SHALL use other.

#### Scenario: Text output precedes premature closure

- **WHEN** a provider stream emits text output and closes without a terminal part
- **THEN** the partial text is available from the result
- **AND** the result has no premature-closure error
- **AND** the partial step is recorded with finish reason `other`
- **AND** `OnStepFinish` is called for that step

#### Scenario: Partial step stream lifecycle without continuation

- **WHEN** a non-empty incomplete provider stream is finalized
- **AND** existing tool-loop rules do not start another provider step
- **THEN** the full stream emits `finish-step`
- **AND** it emits a stream finish with finish reason `other`

#### Scenario: Partial tool-call step retains unresolved calls

- **WHEN** a non-empty incomplete provider stream contains executable client tool calls without results
- **THEN** the partial step is recorded with finish reason `other`
- **AND** `StreamText` does not execute the tools or start a continuation step

### Requirement: Step start follows the provider stream

`StreamText` SHALL emit `StreamStartStep` once per step on the first provider part processed after any `stream-start` parts. It SHALL include the warnings from `stream-start` and the step request metadata. Tool parts withheld by the effective tool choice SHALL NOT trigger `StreamStartStep`. This boundary SHALL be independent of the first-chunk timeout, which waits for semantic model output. Receiving an eligible semantic part SHALL stop the first-chunk timer before emitting downstream events for that part.

#### Scenario: The first part follows stream start

- **WHEN** the provider sends `stream-start` followed by a part that is not withheld
- **THEN** `StreamStartStep` SHALL carry the provider warnings, if any, and precede that part's downstream events
- **AND** the UI stream SHALL emit `start-step` without exposing the warnings as UI chunk fields

#### Scenario: Stream start alone is followed by EOF

- **WHEN** the provider stream ends after only `stream-start`
- **THEN** the full stream and the UI stream SHALL emit `start`, then `error`, without a step lifecycle event

### Requirement: Incomplete output classification follows the baseline

Model output classification SHALL follow the registered upstream baseline, distinguishing output-bearing parts from administrative, raw, finish and error parts.

#### Scenario: Administrative-only incomplete stream has no model output
- **WHEN** a stream contains only stream-start, response-metadata or raw parts before premature closure
- **THEN** those parts SHALL NOT turn the empty incomplete stream into a retained partial-output step.

### Requirement: Cancellation is not partial completion

Context cancellation while reading a provider stream SHALL use abort behavior rather than incomplete-stream finalization. Output received before cancellation SHALL NOT cause the canceled step to execute pending tools, emit `finish-step`, or be recorded unless the provider step had already completed under the existing cancellation rules.

#### Scenario: Cancellation follows a tool call

- **WHEN** a provider stream emits a tool call
- **AND** the context is canceled before a terminal part arrives
- **THEN** the tool is not executed as partial-stream completion
- **AND** no `finish-step` is emitted for the canceled step
- **AND** the canceled step is not recorded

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

### Requirement: Step content preserves provider order

StreamText SHALL build StepResult.Content and response content from recorded provider sequence. Text/reasoning/sources/regular files/tool calls/tool results/approval requests SHALL retain relative provider order and metadata. StepResult.Text SHALL join each text part's whole text in the order the parts first appeared, as upstream's step `text` does, not in delta arrival order. Locally created post-stream approvals/results SHALL append exactly once.

#### Scenario: Provider content is interleaved

- **WHEN** a provider emits files, tool calls, text, reasoning, sources, and provider tool results in an interleaved sequence
- **THEN** `StepResult.Content` and response-message content SHALL preserve that sequence
- **AND** each represented part SHALL retain its provider metadata

#### Scenario: Text part deltas interleave

- **WHEN** text parts `t1` and `t2` start in that order and their deltas arrive as `t1` `{"name":`, `t2` `note`, `t1` `"a"}`
- **THEN** `StepResult.Text` SHALL be `{"name":"a"}note`

#### Scenario: Empty recorded text remains step content

- **WHEN** a provider emits a text start and end without a text delta
- **THEN** `StepResult.Content` SHALL retain the empty text part in its recorded position
- **AND** response-message content SHALL retain it in that position if provider metadata was supplied for the part, and omit it otherwise

#### Scenario: Local tool content follows recorded content

- **WHEN** tool approval requests, tool approval responses, or client-executed tool results are created after provider streaming
- **THEN** they SHALL appear exactly once after the recorded provider content

#### Scenario: Step state has no recorded content

- **WHEN** content is built from manually constructed step fields without a recorded provider sequence
- **THEN** reasoning, text, tools, sources, and files SHALL be emitted in that deterministic grouped order

### Requirement: ToolResults lists final result outcomes

StepResult.ToolResults SHALL contain final tool-result outcomes from local and provider execution. It SHALL NOT include tool errors, invalid-call errors, synthetic approval denials, or preliminary outputs. Membership SHALL be independent of the output payload and its model-facing encoding. Retained results SHALL follow Go's existing tool-call order for completed steps.

#### Scenario: Failed call still resolves the tool loop

- **WHEN** local tool execution returns an error
- **THEN** the step and collection SHALL expose it as tool-error content, not as a ToolResults entry
- **AND** stream events and the terminal execution callback SHALL retain the call ID and error
- **AND** history and continuation SHALL still use its correlated execution outcome
- **AND** step callbacks, final callbacks, and StopWhen SHALL see the same ToolResults membership as the public result

#### Scenario: Ordinary tool result with error-looking data

- **WHEN** an ordinary result contains error-looking data or has an error-shaped model-facing encoding
- **THEN** it SHALL still appear in ToolResults

### Requirement: Collected results project all recorded steps

StreamText, GenerateText and ToolLoopAgent results SHALL derive Content, ToolCalls, ToolResults, Files and Sources by concatenating every recorded step's values in step order, mirroring upstream `steps.flatMap`. Text, Reasoning, FinishReason, Response and ProviderMetadata SHALL describe the final recorded step. StreamTextResult accessors on error and cancellation SHALL project the steps recorded before termination.

#### Scenario: Multi-step collections retain earlier steps

- **WHEN** a tool step emits reasoning, cited text, a source, a file and a tool call, and the next step emits reasoning, a source and final text
- **THEN** Content, ToolCalls, ToolResults, Files and Sources SHALL contain both steps' values in order
- **AND** aggregated content SHALL keep each part's provider metadata, including citations
- **AND** Text and Reasoning SHALL contain only the final step's values

#### Scenario: No recorded step

- **WHEN** the invocation fails before recording any step
- **THEN** the aggregated collections and `ResponseMessages` SHALL be nil

#### Scenario: Returned collections are caller owned

- **WHEN** a caller replaces elements of, or appends to, an aggregated collection or `ResponseMessages` slice returned by a StreamTextResult accessor
- **THEN** later accessor calls and recorded steps SHALL be unaffected

### Requirement: Finish callback state follows the result projection

OnFinishState SHALL mirror the upstream end event. Its embedded StepResult SHALL hold the final recorded step with Content, ToolCalls, ToolResults, Files and Sources replaced by the all-step projection, Warnings by the StreamTextResult's accumulated warnings and Usage by total usage. ResponseMessages SHALL equal the result's full response-message history; Steps SHALL hold every recorded step.

#### Scenario: Multi-step finish callback aggregates

- **WHEN** OnFinish runs after a tool step and a final text step
- **THEN** its Content, ToolCalls, ToolResults, Files, Sources and ResponseMessages SHALL equal the corresponding result accessors
- **AND** Text, Reasoning, StepNumber, FinishReason, Response and ProviderMetadata SHALL describe the final step
- **AND** Usage SHALL equal TotalUsage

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

### Requirement: None withholds tool events from the current model call

Under effective none, StreamText SHALL withhold normalized tool input, calls, results (including provider failures and preliminary results) and provider approval requests from the full and UI streams, OnChunk and recorded step/response content. Withheld events SHALL NOT run tool input callbacks, trigger input errors or partial-step retention, satisfy the first-chunk deadline, or reset the chunk timeout. Opt-in raw chunks are not normalized tool events and retain their existing handling.

#### Scenario: Local and provider tool events with none
- **WHEN** a model call under none emits text and structured tool calls with input events, provider results or approval requests
- **AND** the provider stream finishes without cancellation or a provider error
- **THEN** full and schema-parsed UI streams SHALL retain the text and carry one terminal semantic error without any of those tool events
- **AND** assembled UI messages and recorded response content SHALL have no tool parts from the call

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

### Requirement: Completed choice failure notifications and termination

Choice failure SHALL surface exactly once as tool-choice StreamError, stored result error and OnError. OnStepFinish/OnFinish SHALL run once for the failed completed step/invocation with retained data. Final finish SHALL use unified error and retained aggregate usage, not empty success. No retry/continuation SHALL follow regardless of stop conditions or client/provider call resolution.

#### Scenario: Semantic failure has one notification per surface
- **WHEN** a completed choice failure reaches invocation finalization
- **THEN** StreamError, result error and OnError SHALL each expose it once, with one completion callback per step/invocation and error finish with total usage.

### Requirement: Generated choice failures retain existing error APIs

GenerateText and ToolLoopAgent.Generate SHALL retain nil, error returns; existing completion callbacks SHALL expose retained completed-call data. No partial-result or new error API SHALL be required. ToolLoopAgent.Stream SHALL retain StreamText streaming-result behavior.

#### Scenario: Generate choice failure remains nil result and error
- **WHEN** a generated Agent call completes with a choice violation
- **THEN** it SHALL return nil, error while existing completion callbacks retain completed-call data without a new partial-result API.

### Requirement: Stream-wide text and reasoning identifiers
StreamText SHALL preserve the first occurrence of each provider text/reasoning
identifier and reserve a unique replacement for later collisions across steps.
Text and reasoning SHALL use independent identifier namespaces. Matching deltas
and end parts SHALL use the reserved start identifier; generated collisions SHALL
receive deterministic numeric suffixes without repeatedly invoking the generator.

#### Scenario: Provider reuses IDs across steps
- **WHEN** multiple steps each emit text or reasoning with the same provider ID
- **THEN** their emitted start identifiers are unique within that content family
- **AND** deltas and ends identify their corresponding starts
- **AND** the frontend assembles separate text/reasoning parts without overwriting prior steps

#### Scenario: Custom generator also collides
- **WHEN** the replacement generator returns an identifier that is already reserved
- **THEN** a numeric suffix is advanced until the identifier is unique

### Requirement: Cancellation releases an unread stream

Stopping FullStream reads SHALL NOT keep a canceled run alive. Parts fitting the buffer SHALL be delivered even after cancellation, including abort for reading consumers. When full and context canceled by caller or total/step/first-chunk/chunk timeout, a part SHALL be dropped so the run goroutine returns, FullStream closes, and Wait/blocking accessors return.

#### Scenario: Abandoned stream finishes after cancellation

- **WHEN** a consumer reads one part from `FullStream`, stops reading until the buffer is full, and cancels the context
- **THEN** the run goroutine returns, `FullStream` is closed, and `Wait()` returns

#### Scenario: Abandoned stream finishes after a timeout

- **WHEN** a consumer reads one part from `FullStream`, stops reading until the buffer is full, and a configured total timeout then expires without the caller canceling
- **THEN** the run goroutine returns, `FullStream` is closed, and `Wait()` returns

#### Scenario: A reading consumer still receives post-cancellation parts

- **WHEN** the context is canceled while a consumer is still reading `FullStream` and the buffer has room
- **THEN** the `abort` part is delivered to that consumer and `FullStream` then closes, with no `finish` part, as for any canceled stream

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

### Requirement: Interrupted steps end the invocation

A step whose provider finish is `interrupted` SHALL keep its visible partial output, usage, provider metadata and raw finish, emit no error solely for the interruption, and end the invocation. Required and named tool choice SHALL NOT be enforced. A none-choice violation SHALL use unified finish error; otherwise the unified finish SHALL remain interrupted. Local tools SHALL NOT execute, and no subsequent model request SHALL start, even when approval denials would otherwise satisfy continuation.

#### Scenario: Interrupted output without a required call
- **WHEN** a step with required or named tool choice finishes `interrupted` with text and no matching call
- **THEN** no tool-choice error SHALL be emitted, the text, usage and provider metadata SHALL be retained, step and invocation callbacks SHALL report `interrupted`, and the UI finish chunk SHALL carry `finishReason: "interrupted"`

#### Scenario: Interrupted step with tool calls
- **WHEN** a step finishes `interrupted` with local tool calls, whether approved, denied or without approval
- **THEN** no tool SHALL execute and no further model request SHALL start

#### Scenario: Interrupted none response containing a call
- **WHEN** a step under none returns a structured tool call and finishes `interrupted`
- **THEN** the call SHALL be withheld and the step SHALL complete with a tool-choice error, retaining usage and raw finish

#### Scenario: Frontend does not continue automatically
- **WHEN** `useChat` receives a Go UI stream ending in an `interrupted` finish with a client tool call and the caller later adds its tool output
- **THEN** `sendAutomaticallyWhen` SHALL NOT trigger another request

### Requirement: Results expose the final recorded step

StreamTextResult and GenerateTextResult SHALL expose `FinalStep() (StepResult, bool)`. It SHALL return the last recorded step with true, or the zero step with false if no step was recorded. Agent results SHALL expose the same accessor. The accessor SHALL NOT change aggregate fields, step recording, or generation errors.

#### Scenario: Multi-step generation

- **WHEN** StreamText, GenerateText, or an Agent records multiple steps
- **THEN** the accessor SHALL return the final entry of the step history by value rather than an all-step projection
- **AND** the stream accessor SHALL wait for result completion without consuming events on behalf of the caller

#### Scenario: Error or cancellation interrupts a stream

- **WHEN** a stream fails or is canceled
- **THEN** the accessor SHALL return the last retained recorded step, or false if none was recorded
- **AND** an interrupted step not present in the recorded history SHALL NOT become the final step

#### Scenario: Assigning fields on the returned step

- **WHEN** a caller reassigns fields on the returned value
- **THEN** the recorded step SHALL be unaffected
- **AND** nested data SHALL remain shared as with the existing step history; callers SHALL copy nested data before modifying it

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

### Requirement: Step request retention is opt-in

StreamText, GenerateText and ToolLoopAgent SHALL omit request bodies and request messages from step results and step-start events unless explicitly requested. The two opt-ins SHALL be independent. Retention SHALL NOT alter the provider request, provider middleware capture, raw-chunk handling, or the built-in UI projection. Application metadata callbacks can still use retained step-start data.

#### Scenario: Default retention omits request evidence

- **WHEN** a provider returns a request body and the caller does not opt in
- **THEN** the body and model messages SHALL be absent from the recorded step and any full-stream step-start event

#### Scenario: Body-only opt-in retains provider request evidence

- **WHEN** the caller requests only the request body
- **THEN** the provider's body, if available, SHALL appear in the recorded step and any full-stream step-start event
- **AND** request messages SHALL remain absent

#### Scenario: Message opt-in follows step preparation

- **WHEN** the caller requests request messages and step preparation overrides the messages or a tool result leads to a continuation
- **THEN** the step-start event and recorded step SHALL reflect the effective model messages for that step, before provider prompt normalization
- **AND** a missing provider request body SHALL NOT prevent capturing those messages
- **AND** later changes to the source model-message and content slices SHALL NOT change previously captured messages

#### Scenario: Agent call overrides reusable retention

- **WHEN** a ToolLoopAgent call explicitly supplies a retention configuration
- **THEN** that configuration SHALL override the reusable configuration for that call without changing later calls

#### Scenario: Provider capture stays available

- **WHEN** provider middleware observes a request body and the caller uses default step request retention
- **THEN** provider middleware SHALL still receive the original request body

### Requirement: Keep-alives are not generated output

StreamText SHALL forward typed pings to FullStream and OnChunk without waiting for tool buffers to flush. Pings SHALL NOT satisfy the first-output deadline, extend chunk deadlines, or add to generated content. They SHALL have no UI chunk representation.

#### Scenario: Provider pings while waiting for output

- **WHEN** a provider sends repeated pings before first output or between output chunks
- **THEN** the pings SHALL reach the full stream and its callbacks in provider order
- **AND** the corresponding first-output or chunk deadline SHALL still expire if no model output arrives in time

#### Scenario: Only typed pings before EOF

- **WHEN** the provider emits a typed ping before any part that opens the step, then closes without a finish
- **THEN** the ping SHALL open the step normally but SHALL NOT prevent the no-output error
- **AND** the UI stream SHALL include the normal lifecycle and error chunks, but no ping chunk

#### Scenario: Typed ping between text chunks

- **WHEN** a text stream with typed pings is converted to UI chunks
- **THEN** the default UI stream SHALL emit the same chunks as it would without the pings
