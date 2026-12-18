# Spec Delta

## ADDED Requirements

### Requirement: Converse candidate preserves mapped ownership

For a Bedrock candidate, the Gateway SHALL check the effective `amazonBedrock` or legacy `bedrock` call options before signing. It SHALL refuse consumed options or headers that could replace the authorized destination, mapped prompts, tool declarations or tool choice, or bypass the expected signing, transport or execution. Unrelated providers, unsupported scopes and inert aliases SHALL NOT inherit this restriction.

#### Scenario: Native raw overrides cannot replace mapped values
- **WHEN** effective Bedrock call options can override mapped prompt, inference settings, tools, output schema or choice, or switch the authorized AWS project
- **THEN** the Bedrock candidate SHALL refuse the request safely before credential retrieval and native I/O

#### Scenario: Raw tool config is checked by its actual effect
- **WHEN** the effective namespace supplies raw `toolConfig`
- **THEN** the candidate SHALL refuse it if it can inject native tools or tool choice into a request with no mapped native tool config
- **AND** an inert value that native mapping replaces with its own tool config SHALL NOT cause refusal or change the emitted tool config

#### Scenario: Caller cannot inject signing or transport headers
- **WHEN** the mapped request supplies a Bedrock signing, credential, resource-selection or transport replay header, including `X-Amz-Security-Token` with any HTTP header casing
- **THEN** the Bedrock candidate SHALL refuse it before signing, with no header value in the error

#### Scenario: Native precedence and harmless fields remain usable
- **WHEN** the request supplies safe Bedrock native fields such as `guardrailConfig`, `requestMetadata`, `serviceTier` or supported additional model settings, with a protected-looking key in an inert option alias, non-consuming scope or opaque metadata value
- **THEN** safe fields SHALL follow native conversion and precedence without mutation, blanket rejection or namespace merging
- **AND** a non-null `amazonBedrock` object SHALL keep the legacy alias inert; absent or null modern options SHALL allow legacy consumption and protections
