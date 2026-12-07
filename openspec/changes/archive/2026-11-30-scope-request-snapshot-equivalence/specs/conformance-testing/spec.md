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
- **WHEN** the expected and actual provider request envelopes contain the same tool declarations in different order
- **THEN** the request input assertion fails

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
Tool results SHALL retain their wire shapes in captured and stored snapshots. Comparison MAY relax equality only for the two specified Anthropic Messages fields on POST requests. It SHALL NOT parse JSON encoded inside strings.

#### Scenario: Missing hosted web search result age
- **WHEN** the only difference is null versus absent `page_age` inside an Anthropic Messages assistant hosted web search result
- **THEN** the request input assertion passes

#### Scenario: Tool result shape or metadata differs
- **WHEN** a tool-result string is replaced by a JSON value or a text block loses metadata
- **THEN** the request input assertion fails

#### Scenario: Bare Anthropic text block and shorthand
- **WHEN** an Anthropic Messages user `tool_result` has either a scalar string or exactly one block with only `type: text` and the identical `text`
- **THEN** the request input assertion passes without changing either stored representation

#### Scenario: JSON-looking text is opaque
- **WHEN** a tool-result string changes even if the old and new strings encode the same JSON object
- **THEN** the request input assertion fails
