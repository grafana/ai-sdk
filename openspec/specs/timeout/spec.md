## Purpose

Define total, per-step, and per-chunk timeout behavior across language-model operations, including retry cancellation and context propagation.

## Requirements

### Requirement: Timeout configuration option
The system SHALL accept `WithTimeout(TimeoutConfig)` on `StreamText` and `GenerateText` and through agent options. Operation, step, model output, and local tool deadlines SHALL be opt-in.

#### Scenario: No timeout configured
- **WHEN** a call has no timeout configuration
- **THEN** the system SHALL NOT impose deadlines beyond the caller's context

#### Scenario: Partial timeout configured
- **WHEN** only the step timeout is configured
- **THEN** the system SHALL apply the per-step budget without additional total, model output, or tool deadlines

### Requirement: Total timeout
When `Total` is set, the system SHALL abort the entire operation (all steps) if the total elapsed time exceeds this duration. Abort SHALL propagate via context cancellation.

#### Scenario: Total timeout exceeded
- **WHEN** `Total` is set to 30s and the operation takes longer than 30s across multiple steps
- **THEN** the system SHALL cancel the context and abort the operation

#### Scenario: Total timeout covers all steps
- **WHEN** `Total` is set to 10s, step 1 takes 6s, and step 2 takes 6s
- **THEN** the system SHALL abort during step 2 because total time exceeds 10s

### Requirement: Step timeout
The step timeout SHALL cover model execution and retries and SHALL remain active through the step's local tool execution. It SHALL reset for each new step. Once the step timeout fires, the entire operation SHALL abort.

#### Scenario: Step timeout exceeded
- **WHEN** a model invocation outlasts its step budget
- **THEN** the SDK SHALL cancel the model invocation

#### Scenario: Step timeout resets between steps
- **WHEN** a completed step is followed by another step
- **THEN** the new step SHALL receive a fresh step budget

#### Scenario: Step timeout aborts entire operation
- **WHEN** the step timeout fires during a multi-step tool loop
- **THEN** the entire operation SHALL abort, including cancellation of any running local tool in that step

### Requirement: Chunk timeout (stall detection)
The first-output timeout SHALL cover the wait for initial semantic model output after the provider stream starts. The inter-output timeout SHALL cover gaps between semantic model output parts. These timers SHALL apply to streaming only. Finish, error, and stream closure SHALL clear active model output timers. Non-empty text, reasoning and tool-input deltas, files, reasoning files and tool calls SHALL count as semantic output unless withheld by the effective tool choice.

#### Scenario: Chunk timeout triggers on stall
- **WHEN** a provider has begun semantic output and sends no further semantic output before the inter-output timeout
- **THEN** the system SHALL cancel the operation

#### Scenario: Chunk timeout resets on each part
- **WHEN** a provider sends a semantic output part before the inter-output timeout
- **THEN** the system SHALL refresh the inter-output timer

#### Scenario: Non-content events do not extend the timeout
- **WHEN** a provider sends only metadata or other non-output events while an output timer is active
- **THEN** the timer SHALL remain on its existing schedule

#### Scenario: Keep-alives do not reset the timer
- **WHEN** pings arrive while the inter-output timer is active, but no semantic output arrives before it expires
- **THEN** the system SHALL cancel the operation

#### Scenario: Provider output resumes after finish or error
- **WHEN** a provider sends another semantic output part after finish or error on a still-open stream
- **THEN** only the inter-output timer SHALL restart

#### Scenario: Provider finishes before a long-running tool
- **WHEN** local execution continues after the provider stream has finished
- **THEN** the model output timers SHALL NOT cancel the step
- **AND** caller, total, step, and configured tool deadlines SHALL remain effective within their own scopes

#### Scenario: Chunk timeout not applied to GenerateText
- **WHEN** first-output or inter-output timeouts are configured on a generate call
- **THEN** the generate call SHALL ignore those timers but retain any configured tool deadlines

### Requirement: Transformed streams measure model-output time while waiting for the provider

For an opted-in transform chain, first-output and inter-output timers SHALL count time spent waiting for provider parts, not time spent processing them downstream. Waiting SHALL resume with the remaining budget unless semantic output refreshes it. Caller, total, step, and tool deadlines SHALL retain their existing scopes.

#### Scenario: A queued finish waits behind a slow transform

- **WHEN** a hook paces a text delta for longer than the chunk budget while the provider finish is ready
- **THEN** the transform SHALL retain the text, finish reason, and usage without a model-output timeout

#### Scenario: A provider stalls after the transform returns

- **WHEN** provider intake resumes but semantic output does not arrive before the remaining wait budget expires
- **THEN** the model-output timeout SHALL still cancel the operation
- **AND** metadata and keep-alives SHALL NOT refresh that budget

### Requirement: Timeout cancels retry
Operation-wide cancellation SHALL prevent further provider retries and interrupt any in-progress retry delay. Cancellation of only a tool context SHALL NOT cancel provider retries.

#### Scenario: Step timeout during retry delay
- **WHEN** the step budget expires during provider retry backoff
- **THEN** the SDK SHALL cancel the operation without another attempt

#### Scenario: Total timeout prevents retries
- **WHEN** the total budget expires before the next attempt
- **THEN** the SDK SHALL abort without another attempt

### Requirement: Timeout uses context cancellation
Operation-wide cancellation SHALL propagate to provider calls, retry waits, and running tools. An individual tool deadline SHALL cancel only that execution's context.

#### Scenario: Context hierarchy
- **WHEN** a total timeout expires before the step budget or a running tool's individual deadline
- **THEN** the operation and local execution contexts SHALL be canceled

### Requirement: Local tool execution deadlines
A positive `Tool` duration SHALL configure the default deadline for each local tool execution. An entry in `Tools`, keyed by the exact tool name, SHALL replace the default for that name. A present non-positive entry SHALL expire immediately. This policy SHALL apply to unary and streaming tools, including calls resumed after approval, in streamed, generated, and agent calls.

#### Scenario: Override and default apply independently
- **WHEN** a step executes two tools with a default timeout and an override for only one tool
- **THEN** each tool SHALL receive its own context with the appropriate deadline
- **AND** expiry of one tool context SHALL NOT cancel the other tool, the step, or the operation

#### Scenario: Queued local call
- **WHEN** a local tool has a configured deadline and waits for approval or an execution slot
- **THEN** its deadline SHALL start only at execution, after admission and the start callback

#### Scenario: Caller or operation deadline expires first
- **WHEN** the caller, total, or step budget cancels the operation while a local tool is running
- **THEN** the running tool's context SHALL be canceled even if its individual deadline has not expired

#### Scenario: Cooperative streaming tool expires
- **WHEN** a local tool emits preliminary output and returns a context error after its deadline
- **THEN** the SDK SHALL preserve preliminary output already emitted and produce the usual final tool error
- **AND** the finish callback SHALL follow execution and report failure

#### Scenario: Preliminary output waits for delivery
- **WHEN** a tool's preliminary output callback is waiting to enqueue output and the tool context is canceled
- **THEN** the callback SHALL unblock with the cancellation error

#### Scenario: Local tool does not honor cancellation
- **WHEN** an execution ignores its context's cancellation
- **THEN** the SDK SHALL NOT promise to stop the execution, release its slot before it returns, or reverse its effects
