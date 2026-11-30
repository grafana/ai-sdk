## MODIFIED Requirements

### Requirement: Order-insensitive JSON object comparison
Body comparison SHALL ignore JSON object field ordering and otherwise preserve fields, wire value types, array ordering and request sequence. Only declared provider request comparison rules may relax this equality.

#### Scenario: Same object fields in different order
- **WHEN** the expected and actual request bodies contain the same JSON object fields with the same values but in different serialized order
- **THEN** the request input assertion passes

#### Scenario: Ordered array differs
- **WHEN** the expected and actual request bodies differ only in the order of an application array, even one named `tools`
- **THEN** the request input assertion fails

#### Scenario: Tool declaration array differs only by order
- **WHEN** the expected and actual provider request envelopes contain the same recognized tool declarations in different order
- **THEN** the request input assertion passes

#### Scenario: Multi-step request order differs
- **WHEN** the Go provider sends semantically matching requests in a different step order than the expected request snapshots
- **THEN** the request input assertion fails

## ADDED Requirements

### Requirement: Complete request JSON
The harness SHALL decode exactly one JSON value from each nonempty request body and each saved snapshot line.

#### Scenario: Trailing content is not a request
- **WHEN** otherwise valid JSON is followed by non-whitespace bytes or a second JSON value in the request body or snapshot line
- **THEN** decoding fails

### Requirement: Provider request comparison rules
Tool results SHALL retain their wire shapes in captured and stored snapshots. Comparison MAY relax equality only at the provider envelope paths and for the equivalences described below.

#### Scenario: Tool declarations
- **WHEN** two requests differ only in recognized tool declaration order at Anthropic Messages, OpenAI Responses, or OpenAI-compatible Chat Completions `tools`, or Bedrock Converse or Converse Stream `toolConfig.tools`
- **THEN** the request input assertion passes

#### Scenario: Declaration position affects the wire request
- **WHEN** Anthropic declarations with a cache breakpoint or duplicate wire names move, or tools reorder inside an OpenAI namespace
- **THEN** the order difference remains significant

#### Scenario: Missing hosted web search result age
- **WHEN** the only difference is null versus absent `page_age` inside an Anthropic Messages assistant hosted web search result
- **THEN** the request input assertion passes

#### Scenario: Typed JSON result string member order
- **WHEN** Anthropic tool-result strings or OpenAI Responses function output strings each encode the same JSON object as an independently typed client JSON result for that unique call
- **THEN** the request input assertion passes even if serialized member order differs

#### Scenario: Parallel tool results use a grouped identity
- **WHEN** an OpenAI Responses function result is emitted under the parent call ID of grouped child results
- **THEN** child prompt results cannot authorize reformatting the grouped output

#### Scenario: Tool result shape or metadata differs
- **WHEN** a tool-result string is replaced by a JSON value or a text block loses metadata
- **THEN** the request input assertion fails

#### Scenario: Bare Anthropic text block and shorthand
- **WHEN** an Anthropic Messages user `tool_result` has either a scalar string or exactly one block with only `type: text` and the identical `text`
- **THEN** the request input assertion passes without changing either stored representation

#### Scenario: JSON-looking text is opaque
- **WHEN** a serialized object is reformatted in an Anthropic or OpenAI Responses tool result without independently typed JSON provenance for its call
- **THEN** the request input assertion fails
