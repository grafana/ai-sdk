# tool-call-preparation Specification

## Purpose

Give SDK callers control over provider definition order and over the final inputs of model-generated tool calls.

## Requirements

### Requirement: Partial provider tool order

Text generations and tool-loop agents SHALL allow a partial order for provider tool definitions after active-tool selection and caller routing. The SDK SHALL include each listed eligible name once, in list order, followed by unlisted definitions in alphabetical order.

#### Scenario: Order an active subset

- **WHEN** the active definitions are `alpha`, `beta`, and `gamma`, and the order contains `gamma`, a filtered-out name, and `gamma` again
- **THEN** the provider receives `gamma`, `alpha`, `beta` in that order

#### Scenario: Override the order for one step

- **WHEN** step preparation supplies a non-nil order
- **THEN** that order replaces the call order only for that step
- **AND** an explicit empty override uses alphabetical order

### Requirement: Repair an invalid model-generated call once

An optional repair callback SHALL receive a failed call, its validation error, and the step's model-visible tools and conversation when a tool set is configured. The SDK SHALL validate the replacement once without changing the call ID or execution provenance. A local replacement SHALL name a model-visible tool. A provider-executed call SHALL retain its name.

#### Scenario: Repair a call to an unavailable tool

- **WHEN** repair replaces an unavailable tool name with an available name and supplies valid arguments
- **THEN** the final call uses the available tool with those arguments and keeps the original call ID

#### Scenario: Repair renames a streamed call to a different tool kind

- **WHEN** a static input start is followed by an accepted repair to a dynamic tool, or the reverse
- **THEN** the UI stream retains the input start's presentation kind and publishes the repaired tool name and input under the original call ID
- **AND** the Go result retains the repaired tool's actual kind

#### Scenario: Repair fails

- **WHEN** repair declines, returns an error, or returns another invalid call
- **THEN** the SDK reports the original call as invalid without a second repair attempt or execution

#### Scenario: Cancel while repairing

- **WHEN** the generation is canceled during repair
- **THEN** the SDK stops waiting and does not publish or execute a repaired call

### Requirement: Refine validated inputs before use

An optional per-tool refinement callback SHALL run after successful input validation or repair. The SDK SHALL validate changed arguments before using them for the final call event, lifecycle callbacks, approval, execution, and response history. Incremental input deltas SHALL still reflect the model's raw output.

#### Scenario: Refine a repaired input

- **WHEN** repair makes the input valid and the tool has a refinement callback
- **THEN** the callback receives the repaired input
- **AND** the finalized call, execution, and continuation history use the same refined input

#### Scenario: Refinement fails

- **WHEN** refinement returns an error or input that fails JSON, schema, or custom validation
- **THEN** the original call is reported as invalid without execution or a repair attempt for the refinement error

#### Scenario: A client approves a refined call on a later request

- **WHEN** a matching approval response is received for a finalized refined call
- **THEN** approval replay continues to validate the finalized input and does not run repair or refinement again

#### Scenario: The effective tool choice withholds tool calls

- **WHEN** the effective tool choice is none
- **THEN** the SDK does not invoke repair or refinement for withheld calls
