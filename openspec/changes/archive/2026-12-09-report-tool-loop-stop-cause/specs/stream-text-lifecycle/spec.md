# Spec Delta

## ADDED Requirements

### Requirement: Invocation results explain the tool loop stop cause

Every normally finalized invocation SHALL expose a typed stop cause on its stream finish, generated result, and completion callback. The streaming result SHALL expose the same cause through a blocking accessor. Agent results SHALL inherit this contract. The cause SHALL be separate from the final model finish reason and SHALL NOT add a field to UI message chunks.

#### Scenario: Model finishes the task

- **WHEN** a model answers without client calls requiring continuation, including after successful tools
- **THEN** the cause SHALL be `model`, even when a step-count condition also matches

#### Scenario: A step limit ends a runnable loop

- **WHEN** all client calls have results or denials and a stop condition prevents the next step
- **THEN** the cause SHALL be `stop-condition`, including the Agent default limit

#### Scenario: A client call needs external execution

- **WHEN** a step finishes with `stop` or `tool-calls`, a client call has no result, and no manual approval is pending
- **THEN** the cause SHALL be `tool-without-execute`, even when a stop condition also matches

### Requirement: Pending approvals and model cutoffs classify stops

An interrupted model call SHALL report `model`. Otherwise unresolved client calls SHALL report `model` for finish reasons other than `stop` or `tool-calls`; for executable finishes, a pending nonautomatic approval SHALL report `approval`. With no client continuation, a pending nonautomatic provider approval SHALL also report `approval`. Automatic approvals and denials SHALL NOT count as pending user approvals.

#### Scenario: A local or provider tool awaits approval

- **WHEN** an executable client call or a provider-executed tool awaits manual approval
- **THEN** the cause SHALL be `approval`

#### Scenario: The model cuts off an unfinished call

- **WHEN** a call remains unresolved after `length`, `content-filter`, `error`, `other`, or `interrupted`
- **THEN** the cause SHALL be `model`, including when a manual approval request was produced

#### Scenario: An automatic decision is already resolved

- **WHEN** an automatically approved or denied tool is followed by a final model answer
- **THEN** the cause SHALL be `model`, not `approval`

### Requirement: Aborted invocations do not report a stop cause

The streaming stop-cause accessor SHALL return the empty cause and the recorded abort error when cancellation ends the invocation. Cancellation during a tool or after the step completion callback SHALL retain completed steps under existing rules, invoke the abort callback, and skip the invocation completion callback and finish part. A failure without normal finalization SHALL return no cause and its existing stream error.

#### Scenario: Cancellation during tool execution

- **WHEN** a tool cancels the operation context
- **THEN** the streaming stop-cause accessor SHALL return an empty cause and an error matching the cancellation
- **AND** no normal invocation finish SHALL be emitted

#### Scenario: Cancellation from the step completion callback

- **WHEN** the step completion callback cancels the context, including on the last allowed step
- **THEN** the stop-cause accessor SHALL return an empty cause and the cancellation error
- **AND** the completed step SHALL remain available, without an invocation completion callback or finish part

#### Scenario: Provider startup fails

- **WHEN** the provider fails before any step can be finalized
- **THEN** the stop-cause accessor SHALL return an empty cause and the existing stream error
