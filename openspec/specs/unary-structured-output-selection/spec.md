# unary-structured-output-selection Specification

## Purpose

Preserve a provider-selected unary structured answer independently from full response content through extraction middleware and Gateway transport.

## Requirements

### Requirement: Optional unary selection
Provider generate results SHALL carry optional structured-output text independently of full content. Absence and an explicit empty selection MUST remain distinct.

#### Scenario: Missing selection
- **WHEN** a provider does not select structured output text
- **THEN** the result omits the field and full text content remains available for caller fallback

#### Scenario: Explicit empty selection
- **WHEN** a provider selects an empty string
- **THEN** the result carries an empty string rather than omitting the field

### Requirement: Responses final-answer selection
OpenAI Responses and Mantle SHALL select the last final-answer message only for JSON response formats, concatenating its output text and refusal parts without changing full content, annotations, metadata, history or usage.

#### Scenario: Multiple final answers
- **WHEN** a JSON unary response contains commentary and multiple final-answer messages
- **THEN** only the last final-answer message supplies the selection and all content remains in order

#### Scenario: Empty final answer
- **WHEN** the last final-answer message has no content or only empty text
- **THEN** the selection is an explicit empty string

#### Scenario: No JSON selection
- **WHEN** the format is text or absent, or no final-answer message exists
- **THEN** the selection is absent

### Requirement: Middleware transformation
ExtractJSON and ExtractReasoning SHALL transform a present selection using the same configured transformation as text content, without adding duplicate reasoning content from the selection. Other unary wrappers SHALL preserve it.

#### Scenario: Selected text contains wrappers
- **WHEN** selected text contains JSON fences or reasoning tags
- **THEN** the corresponding middleware transforms the selection and full content independently

### Requirement: ProviderWire transport
ProviderWire unary responses and both clients SHALL preserve absent, nonempty and empty selection values. The schema and Go client MUST reject null and non-string selections; the server MUST reject invalid UTF-8 selections.

#### Scenario: Two-client round trip
- **WHEN** the provider supplies a selection through the Gateway
- **THEN** TypeScript and Go clients receive its exact value along with complete content

### Requirement: Stream-collecting core boundary
Go GenerateText and Agent.Generate SHALL retain their existing StreamText collection path. This unary selection SHALL NOT alter streaming parts, UI chunks or high-level collected text parsing.

#### Scenario: Streamed generation
- **WHEN** a high-level Go generation collects a provider stream
- **THEN** it retains the existing text and output behavior without synthesizing a unary selection
