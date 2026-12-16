## MODIFIED Requirements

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
