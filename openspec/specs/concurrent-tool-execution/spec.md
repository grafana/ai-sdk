## Purpose

Define local tool execution limits, cancellation and result ordering for model steps and resumed approvals. By default, eligible tools can execute in parallel; a generation can opt into bounded or sequential execution.

## Requirements

### Requirement: Concurrent tool execution within a step

StreamText, GenerateText, and ToolLoopAgent SHALL accept a local tool call concurrency limit for each generation. An explicit limit SHALL be at least one and SHALL be validated before tool execution or provider invocation. Omission SHALL allow all eligible calls to run concurrently. An agent call setting SHALL override its reusable setting. Eligibility SHALL require a local call with a configured executor that passes existing finish and approval gates.

#### Scenario: A bounded generation has more eligible calls than slots

- **WHEN** a generation sets a limit below the number of eligible calls
- **THEN** no more than that many calls SHALL execute at once
- **AND** eligibility for the next free slot SHALL follow model-call order

#### Scenario: A resumed approval batch arrives out of order

- **WHEN** approved responses arrive in an order different from their model calls and the concurrency limit is one
- **THEN** the local tools SHALL complete sequentially in original model-call order before the next provider call

#### Scenario: Approval revalidation and execution order differ

- **WHEN** local approval responses are out of model-call order
- **THEN** revalidation and policy denials SHALL retain response order
- **AND** approved calls SHALL qualify in response order and only eligible calls SHALL be scheduled in model-call order
- **AND** resumed approved outcomes SHALL be stored in model-call order, independently of stream event order

#### Scenario: Multiple tool calls execute concurrently

- **WHEN** a step has more than one eligible tool call and no limit is configured
- **THEN** all calls SHALL be allowed to execute concurrently

#### Scenario: Single tool call executes normally

- **WHEN** a step has just one eligible call and the context is active
- **THEN** the tool SHALL execute without waiting for any other call

#### Scenario: No eligible tool calls

- **WHEN** a step has no eligible call
- **THEN** no execution goroutine SHALL be started

#### Scenario: Streaming and single-result tools execute together

- **WHEN** both types of tool are eligible and at least two slots are available
- **THEN** both SHALL be allowed to execute concurrently

#### Scenario: A non-positive limit is configured

- **WHEN** a generation explicitly sets the limit to zero or a negative value
- **THEN** it SHALL report a configuration error before executing tools or invoking the provider

### Requirement: Independent error handling per tool

Each tool call SHALL handle errors independently. A failure in one tool's execution SHALL NOT cancel or affect the execution of other concurrent tool calls. Failed tools SHALL produce a `ToolResult` with `ModelOutput.Type` set to `ToolOutputErrorText` containing the error message, matching existing behavior.

#### Scenario: One tool fails while others succeed

- **WHEN** a step has 3 tool calls and the second tool returns an error
- **THEN** the first and third tools complete successfully
- **AND** the second tool produces a `ToolResult` with `ModelOutput.Type == ToolOutputErrorText`
- **AND** `StreamToolError` is emitted for the failed tool
- **AND** `StreamToolResult` is emitted for each successful tool

#### Scenario: All tools fail

- **WHEN** a step has multiple tool calls and all return errors
- **THEN** each tool produces its own `ToolResult` with `ToolOutputErrorText`
- **AND** a `StreamToolError` is emitted for each tool
- **AND** no `StreamToolResult` events are emitted

#### Scenario: ToModelOutput conversion failure handled independently

- **WHEN** a tool executes successfully but its `ToModelOutput` function returns an error
- **THEN** that tool produces a `ToolResult` with `ToolOutputErrorText`
- **AND** other concurrent tools are not affected

### Requirement: Context propagation to tool goroutines

The scheduling context SHALL be propagated to each running execution. Calls still queued when that context is canceled SHALL NOT execute or create tool results. Running tools receive the cancellation signal and remain responsible for returning. Cancellation during resumed approval execution SHALL retain outcomes already produced and prevent the subsequent provider call.

#### Scenario: Cancellation while a queue is occupied

- **WHEN** the generation is canceled while a local tool is running and other tools are waiting for a slot
- **THEN** the running tool SHALL receive the cancellation signal
- **AND** waiting calls SHALL NOT enter execution or its callbacks

#### Scenario: Parent context cancelled during execution

- **WHEN** the context is canceled while several tools are running
- **THEN** each running tool SHALL receive the cancellation signal

#### Scenario: Context values accessible in tool goroutines

- **WHEN** the parent context contains values
- **THEN** each executing tool SHALL be able to access those values through its context

### Requirement: Stream event emission from concurrent goroutines

Model-step and approval-resumed tool events SHALL be emitted by the generation goroutine in event arrival order, not result storage order. Preliminary results SHALL remain observable during execution. OnChunk SHALL NOT be invoked concurrently.

#### Scenario: Events arrive in completion order

- **WHEN** tool B completes before earlier tool A
- **THEN** tool B's final event SHALL be emitted before tool A's final event
- **AND** retained results SHALL follow model-call order

#### Scenario: Error and success events interleave

- **WHEN** a tool fails while other tools are executing
- **THEN** its error event SHALL be emitted independently of the other tools

#### Scenario: A fast result is delivered while a slow tool is still running

- **WHEN** tool B finishes while earlier tool A is still blocked
- **THEN** the client SHALL receive tool B's result without waiting for A

#### Scenario: Emission is serialized

- **WHEN** several tools complete at the same time
- **THEN** final events and their OnChunk callbacks SHALL be delivered one at a time

#### Scenario: A sequential tool emits preliminary results

- **WHEN** a streaming tool publishes a preliminary result with a configured limit of one
- **THEN** the preliminary result SHALL be eligible for delivery without waiting for that tool to complete

### Requirement: Tool results preserve call order

step.ToolResults SHALL follow original step.ToolCalls order regardless of completion or provider-executed, invalid, denied or executed origin, for deterministic next-step messages. Upstream uses arrival order; Go call order is recorded in test/conformance/upstream.yaml. Results for calls outside the step SHALL retain relative position ahead of step results; results for the same call SHALL retain their order.

#### Scenario: Results ordered by call position

- **WHEN** a step has tool calls [A, B, C] and they complete in order [B, C, A]
- **THEN** `step.ToolResults` contains results in order [A, B, C]

#### Scenario: Skipped tools do not occupy result slots

- **WHEN** a step has tool calls [A, B, C] where B is provider-executed
- **THEN** `step.ToolResults` contains results for [A, C] only, in that order

#### Scenario: Rejected and denied calls keep their call position

- **WHEN** a step has tool calls [A, B, C] where A names a tool missing from the tool set, B executes, and C is denied by an approval policy
- **THEN** `step.ToolResults` contains results in order [A, B, C], although A was handled while the model stream was read and C before any tool started

### Requirement: Callback invocation from concurrent goroutines

`OnToolCallStart` and `OnToolCallFinish` callbacks SHALL be invoked from within each tool's goroutine. Callbacks MAY be invoked concurrently from multiple goroutines. Callers providing these callbacks SHALL be responsible for their own goroutine safety.

#### Scenario: OnToolCallStart called before each tool executes

- **WHEN** a step has 3 concurrent tool calls and `OnToolCallStart` is set
- **THEN** `OnToolCallStart` is invoked 3 times, once per tool, before each tool's `Execute` call

#### Scenario: OnToolCallFinish called after each tool completes

- **WHEN** a step has 3 concurrent tool calls and `OnToolCallFinish` is set
- **THEN** `OnToolCallFinish` is invoked 3 times, once per tool, after each tool's execution completes or fails

#### Scenario: Callbacks invoked concurrently

- **WHEN** two tools complete at approximately the same time
- **THEN** their `OnToolCallFinish` callbacks MAY execute concurrently on different goroutines
