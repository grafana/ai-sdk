## MODIFIED Requirements

### Requirement: Explicit unary request subset

The adapter SHALL decode requests into typed Chat fields for the current clients.
The subset supports text, client-owned functions, structured output, reasoning
effort and sampling settings. Unknown protocol fields, unsupported values
(including multiple choices and storage true) and a prompt without content
SHALL fail before model resolution.
Mapping SHALL enforce collection, byte and numeric bounds and relationships
across fields and messages using the same decoded values.

#### Scenario: Unsupported request feature
- **WHEN** an otherwise valid text request includes a field for an unsupported feature
- **THEN** the adapter rejects the request before model resolution.

#### Scenario: Chat caller enables response storage
- **WHEN** a Chat Completions request explicitly sets `store: true`
- **THEN** the adapter returns a Chat Completions `400` error with `param: "store"` before model resolution, regardless of credential source.

#### Scenario: Function continuation
- **WHEN** history contains an assistant function call followed by its matching
  tool result
- **THEN** the adapter maps the result to that function's name and call ID;
  an orphan result is refused.

#### Scenario: Structured response name and self-contained schema
- **WHEN** a supported JSON schema response format supplies its required name
- **THEN** the mapped provider response format preserves the name's presence;
  local references, unions and nested schema vocabulary are retained. External
  resource loading is disabled during compilation.

#### Scenario: Function with no parameters
- **WHEN** a function declaration omits parameters
- **THEN** the adapter supplies an empty object parameter schema.

#### Scenario: Prompt without content
- **WHEN** no message has non-empty text or a function call, such as a single
  user message with empty content
- **THEN** the request fails with `400 invalid_request_error` before model
  resolution; a prompt with any non-empty text or function call is mapped.
