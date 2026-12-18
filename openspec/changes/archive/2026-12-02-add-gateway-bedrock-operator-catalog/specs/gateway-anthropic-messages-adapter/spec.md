# Spec Delta

## ADDED Requirements

### Requirement: Anthropic Messages on Converse candidates

An authorized Anthropic Messages caller SHALL be able to invoke a listed Bedrock candidate in unary and streaming mode, including supported mapped tools and results. Explicit parallel-tool settings SHALL use the Converse adapter's supported Claude mapping when applicable. Adding a Converse candidate SHALL NOT enable direct Messages effort, beta, MCP, skill, server fallback or thinking-history behavior on that candidate.

#### Scenario: Messages-to-Converse native tool round trip
- **WHEN** a Messages request with supported mapped tool use, results or choice selects Bedrock directly or as a configured fallback
- **THEN** the Converse call SHALL receive the supported mapped prompt, tools and settings, not just text or direct-Anthropic controls
- **AND** the caller SHALL receive the existing Messages output subset, including represented tool events, finish and usage in the supported stream lifecycle

#### Scenario: Converse does not reinterpret ignored Messages fields
- **WHEN** a Messages request includes thinking history, an ignored cache-control setting or direct-provider effort and then invokes a Bedrock candidate
- **THEN** the request SHALL retain the existing Messages limitations without inventing a Converse reasoning signature, applying the ignored controls or carrying another candidate's translated options
