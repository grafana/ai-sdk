# Spec Delta

## ADDED Requirements

### Requirement: Anthropic computer toolset member mapping

Anthropic Messages SHALL accept `anthropic.computer_toolset_20260801` as a provider tool. It SHALL map each declared, enabled member returned by the provider to the configured application tool name with the member as the authoritative `action`, and SHALL preserve the toolset identity in Anthropic provider metadata.

#### Scenario: Toolset configuration

- **WHEN** the tool is declared with per-member `enabled` or `deferLoading` arguments
- **THEN** the request SHALL emit a native toolset definition with sparse per-member `enabled` and `defer_loading` settings without a legacy computer beta
- **AND** the adapter SHALL reject multiple declarations of the same native toolset rather than route a member to an ambiguous application name

#### Scenario: Member call in generation or streaming

- **WHEN** the provider returns a member of the declared computer toolset with object input
- **THEN** the tool call SHALL retain its ID and application name and include the provider-selected action
- **AND** streamed input SHALL be emitted with that authoritative action when the block completes or arrives prepopulated in the message start

#### Scenario: Unavailable member or invalid arguments

- **WHEN** the provider returns an undeclared toolset, an unknown or disabled member, or non-object or malformed member input
- **THEN** the provider SHALL report an error and SHALL NOT emit a callable tool call for that member

#### Scenario: Tool call and result replay

- **WHEN** a prior toolset call and its client result are replayed with the tool declaration or Anthropic toolset metadata
- **THEN** the native tool use SHALL include the toolset, member name and input, and the native tool result SHALL retain the toolset and original call ID
