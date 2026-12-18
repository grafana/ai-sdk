## ADDED Requirements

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
