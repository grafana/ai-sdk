# stream-text-transforms Specification

## Purpose

Allow callers to transform orchestrated streaming parts consistently across SDK results, history, callbacks, and client output.

## Requirements

### Requirement: Ordered opt-in transformation

Streaming calls SHALL run configured transformations in registration order over orchestration parts, including locally generated tool parts. Each transform SHALL have invocation-local state and receive the configured tools, including a non-nil empty set when no tools are configured. No transform SHALL run on calls that do not opt in.

#### Scenario: One transform expands text and another filters it

- **WHEN** the first transform emits several parts for one input and the next drops one of those parts
- **THEN** the output and observers receive only the surviving transformed parts in order

### Requirement: Transformed parts drive observation

Structured output, step and final results, subsequent model history, chunk callbacks, and UI serialization SHALL derive from transformed parts. Transforms MUST preserve valid stream boundaries and coherent tool history for continuation.

#### Scenario: A local tool result is rewritten

- **WHEN** a local tool executes and a transform changes its final result
- **THEN** the transformed value appears in the UI stream, chunk and step callbacks, recorded result, and next model prompt

#### Scenario: A hosted tool error is rewritten

- **WHEN** a transform rewrites a preliminary hosted-tool error and a final success follows for the same call
- **THEN** the error remains preliminary and only the final success enters history
- **AND** rewritten final hosted-tool errors retain the model-facing JSON error format

#### Scenario: A tool executes before the first model call from an approval in input history

- **WHEN** an approved tool result is produced before the first model step and subsequently rewritten for streaming
- **THEN** its streamed value is transformed without retroactively rewriting the initial model prompt or adding a model step

### Requirement: Tool execution uses original events

The current step's tool execution, approval and execution callbacks, and eligibility to advance the tool loop SHALL use original calls and outcomes. Transformed parts SHALL NOT be resubmitted for execution.

#### Scenario: A transform changes a tool call's input

- **WHEN** a transform rewrites the observed call's input
- **THEN** the tool runs once with the original input and the observed history retains the transformed input

### Requirement: Stop and flush release producers

A transform's stop request SHALL close source intake and cancel producers without canceling downstream emission. Current emissions SHALL finish and flush callbacks SHALL run once in registration order, with each flush output entering later transforms.

#### Scenario: Stop while the provider would produce more text

- **WHEN** a transform emits a prefix and requests stop before the next source part
- **THEN** the prefix and flushed output remain available, the provider is canceled, and no pending tool or continuation is started
- **AND** no terminal parts are synthesized; without a completed step, collected results report no output even though the streamed prefix is retained
- **AND** graceful stop also releases pending text from Go's structured-output buffer, even when incomplete JSON did not produce a partial value

#### Scenario: The stopping transform supplies terminal parts

- **WHEN** a transform stops the source during an open model step and emits matching content and step boundaries and a final finish
- **THEN** the stream and collected result reflect those boundaries and the finish without a second execution or synthetic finish
#### Scenario: A transform stops before the first model call

- **WHEN** a transform stops on the run-wide start before a model step opens
- **THEN** no model step is recorded even if the transform emits step boundaries

### Requirement: Error and cancellation do not flush or replay

A transformation error or caller cancellation SHALL release producers without flushing, retrying a transform, or executing tools again. Already published parts SHALL remain visible to consumers.

#### Scenario: A transform emits and then returns an error

- **WHEN** a hook emits a part and returns an error
- **THEN** consumers can read that part before the stream error, and no further source parts are processed
- **AND** an unfinished step is not added to the collected result

### Requirement: Smoothing preserves assembled content

Optional smoothing SHALL split text and reasoning on word boundaries with a 10 ms delay by default, with support for line splitting, custom detection, and disabling the delay. It SHALL preserve boundaries, metadata, and assembled content.

#### Scenario: A heartbeat arrives during a partial word

- **WHEN** a ping arrives between text deltas while a partial word is buffered
- **THEN** the ping passes through without forcing a buffer flush and produces no UI chunk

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

### Requirement: Retained setup errors keep their origin

A provider setup or per-step validation error SHALL be retained as a result failure only if its own emitted error or a wrapper of it survives transformation. A buffered event from an earlier recovered step SHALL NOT be substituted for a later setup failure.

#### Scenario: A buffered recovered error is emitted during setup error handling

- **WHEN** a continuation setup fails, a transform filters that setup error and emits a buffered error from a recovered earlier step
- **THEN** the buffered error remains an observation and does not fail the collected result
