# Spec Delta

## ADDED Requirements

### Requirement: Chat Completions on Converse candidates

An authorized Chat Completions caller SHALL be able to invoke a listed Bedrock candidate in unary and streaming mode. Each attempt SHALL retain the supported mapped options and history. The adapter SHALL NOT send Responses storage or strict-JSON options to Converse; explicit parallel-tool settings SHALL use the Converse adapter's supported Claude mapping when applicable.

#### Scenario: Chat-to-Converse native tool round trip
- **WHEN** a Chat call selects Bedrock directly or as a configured fallback with a supported function, tool result history or explicit tool choice
- **THEN** the native attempt SHALL receive the supported mapped prompt, function and settings in Converse form
- **AND** the caller SHALL receive represented tool output, finish, usage and identity through the existing Chat subset without new native-only response fields

#### Scenario: Chat Bedrock stream fails after commitment
- **WHEN** the Bedrock candidate fails after the stream commits output or effects
- **THEN** the existing Chat streaming failure behavior SHALL apply and no later candidate SHALL run
