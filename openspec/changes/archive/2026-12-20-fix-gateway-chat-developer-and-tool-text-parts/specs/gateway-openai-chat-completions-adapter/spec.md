# Spec Delta

## ADDED Requirements

### Requirement: Developer messages and tool text parts

The adapter SHALL accept a `developer` message wherever it accepts a `system`
message and SHALL map it to a provider system message, keeping its position
relative to `system` messages. A `developer` or `system` message after a
non-system message SHALL be refused. The adapter SHALL accept `tool` message
content as a string or as an array of `text` parts, and SHALL map the array to
the tool result text by joining the parts in order. Any other part type in a
`tool` message SHALL be refused.

#### Scenario: Developer instructions
- **WHEN** history starts with a `developer` message followed by a `user` message
- **THEN** the provider prompt starts with a system message holding the developer text

#### Scenario: Developer after the conversation starts
- **WHEN** a `developer` message follows a `user` message
- **THEN** the request fails with `400 invalid_request_error` before model resolution

#### Scenario: Tool result as text parts
- **WHEN** a `tool` message answers an assistant function call with the parts `ab` and `cd`
- **THEN** the provider tool result text is `abcd`
- **AND** an `image_url` part in that message is refused
