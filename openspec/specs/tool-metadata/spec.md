# tool-metadata Specification

## Purpose

Preserve application tool attribution throughout core orchestration and UI message assembly while keeping it outside model requests.

## Requirements

### Requirement: Application metadata propagation
The SDK SHALL accept application tool metadata as a valid JSON object supplied by the caller. It SHALL carry that metadata on tool input-start, call, result and error stream parts, public calls/results, generated content and corresponding UI chunks. Results SHALL retain metadata recorded with their call from the effective configured tool.

#### Scenario: Local success and failure
- **WHEN** a configured static or dynamic tool has metadata and succeeds, rejects input, or fails execution or output conversion
- **THEN** every emitted corresponding call, result or error and UI chunk SHALL retain that metadata, including preliminary outputs and empty objects

#### Scenario: Provider execution
- **WHEN** a provider executes a tool associated with a configured tool call
- **THEN** its result and error SHALL inherit that call's metadata; an unconfigured provider tool SHALL have no application metadata

### Requirement: Metadata isolation and compatibility
The SDK SHALL omit application metadata from provider CallOptions tool definitions and model conversation messages. An unset metadata field SHALL remain absent on public results and UI output chunks. Input UI chunks SHALL retain the existing providerMetadata.toolMetadata fallback only when application metadata is absent.

#### Scenario: No model disclosure
- **WHEN** a metadata-bearing tool executes and a subsequent model step receives its call and result
- **THEN** neither the provider tool definition nor those model messages SHALL contain the application metadata

#### Scenario: Explicit metadata takes precedence
- **WHEN** application metadata and the legacy provider metadata key are both present
- **THEN** input UI chunks SHALL use the application metadata, including an explicitly empty object

#### Scenario: Frontend assembly
- **WHEN** the registered frontend parses the tool chunks and assembles a UI message
- **THEN** the final tool part SHALL retain the application metadata through input and output
