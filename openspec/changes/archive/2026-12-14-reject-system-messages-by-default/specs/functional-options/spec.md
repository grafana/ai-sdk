## ADDED Requirements

### Requirement: Explicit trust for system messages in conversation inputs

StreamText, GenerateText, Agent Stream and Generate, and structured-output helpers SHALL reject system-role conversation messages and explicit `PrepareStep.Messages` replacements containing them before model invocation unless `WithAllowSystemInMessages(true)` is effective. Dedicated instruction and system options SHALL remain available without opt-in.

#### Scenario: Conversation history contains a system message
- **WHEN** submitted model messages or converted UI messages contain a system message and the caller has not opted in
- **THEN** orchestration SHALL reject the input before the first model call with the reason `System messages are not allowed in the prompt or messages fields. Use the instructions option instead.`

#### Scenario: Only dedicated instructions carry system messages
- **WHEN** the caller supplies system messages through dedicated instruction or system options instead of conversation input
- **THEN** orchestration SHALL include those instructions without requiring the opt-in unless the caller replaces the whole prompt with a non-nil `PrepareStepResult.Messages`

#### Scenario: A later step replaces messages with system content
- **WHEN** a `PrepareStep.Messages` override includes a system message and the caller has not opted in
- **THEN** orchestration SHALL reject that override before calling the model for the step

#### Scenario: Replace the entire step prompt
- **WHEN** `PrepareStep` returns non-nil `Messages` and the replacement passes validation
- **THEN** it SHALL replace the whole prompt; configured instructions and `PrepareStepResult.System` SHALL NOT be prepended

#### Scenario: Step callback edits message roles without returning a replacement
- **WHEN** `PrepareStep` mutates the roles in its message slice without returning `Messages`
- **THEN** those role edits SHALL NOT affect the provider prompt

#### Scenario: Trusted conversation is retried
- **WHEN** the caller opts in for messages containing a system role and a retryable model setup failure occurs
- **THEN** the retry SHALL still receive the accepted messages in order

#### Scenario: Agent overrides reusable trust
- **WHEN** a call explicitly disables system messages on an Agent whose reusable setting enables them
- **THEN** system messages in conversation input SHALL be rejected for that call
