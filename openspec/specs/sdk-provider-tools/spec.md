# sdk-provider-tools Specification

## Purpose

Define native provider tool behavior and validation, and bounded Go Gateway client decoding independently of Gateway service activation.

## Requirements

### Requirement: Direct tool validation before backend I/O
Direct native-provider entry points and the Go Gateway client SHALL reject representably populated inactive tool fields before native I/O. Provider tools SHALL NOT carry function-only fields; function tools SHALL NOT carry provider ID/args. Nil Go provider args SHALL normalize to an empty object; non-nil raw argument values SHALL be valid JSON. Structurally valid unsupported IDs SHALL retain native unsupported-feature handling.

#### Scenario: Mixed direct tool variant
- **WHEN** a provider tool has non-nil strict, input schema, input examples or provider options, or nonempty description
- **THEN** generate and stream setup SHALL fail before HTTP

#### Scenario: Nil Go args
- **WHEN** a provider tool has a valid ID/name and nil args
- **THEN** conversion SHALL use empty-object semantics and the Go Gateway request SHALL contain `args: {}`

### Requirement: Independent bounded opaque client metadata

The Go Gateway client SHALL decode tool metadata with its independent object-valued namespace decoder under gateway-provider-metadata, not server DTOs. At supported tool-content/event scopes it SHALL retain unknown namespaces/keys/nested values and omission versus empty objects. It SHALL reject malformed structure under existing protocol bounds, without semantic inventories or MCP/caller projection.

#### Scenario: MCP metadata with extensions
- **WHEN** a tool response contains Anthropic MCP type/serverName together with caller and unknown namespace or extension fields
- **THEN** the client SHALL preserve the complete object-valued metadata without deriving routing, execution or capture authority from it

#### Scenario: Empty tool metadata is distinct from omission
- **WHEN** a tool content part or input/call/result event contains explicit empty metadata
- **THEN** the client SHALL preserve the empty object separately from an omitted metadata field

#### Scenario: Deferred result without a repeated call
- **WHEN** a successful unary or SSE response contains only a supported tool result
- **THEN** the client SHALL decode it without importing server correlation state

### Requirement: Opaque client metadata conveys no authority

Semantic ownership/correlation checks SHALL remain separate from opaque transport. Response identity SHALL remain client-owned. Returned provider metadata SHALL NOT authorize telemetry capture. Client decoding SHALL be independent of Gateway service capability acceptance.

#### Scenario: Service support does not control opaque decoding
- **WHEN** a response has valid opaque metadata for a capability not accepted by the service
- **THEN** client decoding SHALL remain independent and SHALL NOT derive ownership, correlation or telemetry capture authority from it.

### Requirement: Client decoding does not activate Gateway capabilities

Gateway support SHALL depend on request mapping and selected native adapter, not client decoding. Foreign options/opaque returned metadata SHALL NOT independently activate MCP or justify blanket rejection. Existing consumers SHALL compile against updated SDK types in candidate-source checks without Apache-module dependencies on Gateway code.

#### Scenario: Existing service rejection is preserved
- **WHEN** an unsupported request capability reaches the Gateway runtime
- **THEN** the service SHALL safely reject the unsupported capability before invocation

### Requirement: Internal pins and standalone publication checks

Declared first-party requirements SHALL equal the version manifest and SHALL resolve to same-revision source through local replacements. Libraries SHALL publish only through a validated library release pull request, and each published version SHALL pass post-publication proxy verification.

#### Scenario: Publication uses merged pins and standalone checks
- **WHEN** a module or plugin package is prepared for publication
- **THEN** its first-party requirements SHALL equal the manifest versions being released or already tagged, and published library versions SHALL be verified as external consumers after tagging

### Requirement: OpenAI-compatible function arguments from assistant history

The OpenAI-compatible provider SHALL send a string-valued assistant function input as the unchanged `function.arguments` text when it is JSON accepted by the registered upstream parser. Otherwise it SHALL keep the JSON-encoded string. Inputs provided as objects SHALL retain their existing encoding.

#### Scenario: Assistant function call contains already serialized arguments
- **WHEN** a string-valued assistant function input contains a JSON object, array, scalar, or null accepted by the parser
- **THEN** the native Chat request SHALL send the inner JSON text unchanged as `function.arguments`, without an extra layer of quoting

#### Scenario: Assistant function call contains rejected argument text
- **WHEN** a string-valued assistant function input contains malformed or rejected JSON text
- **THEN** the request SHALL send its existing JSON encoding as `function.arguments`

### Requirement: Text-encoded partial tool input survives the complete transport path

Tool-input-start SHALL preserve optional JSON or text input encoding through native providers, core events, UI chunks and Gateway. Omitted encoding SHALL retain JSON parsing. Text deltas SHALL concatenate as raw text during partial UI assembly and persistence/resume, while completed tool-call input SHALL remain JSON-encoded. Final available input SHALL clear the partial encoding marker.

#### Scenario: Text input contains quotes and newlines
- **WHEN** a custom tool streams raw text fragments containing quotes and newlines with text encoding
- **THEN** both Gateway clients SHALL retain the encoding and raw deltas
- **AND** Go and pinned frontend UI assembly SHALL expose the same partial string before and after persistence/resume and the same final parsed input

#### Scenario: Invalid declared encoding
- **WHEN** a consumed tool-input-start encoding is neither JSON nor text
- **THEN** Gateway output and the independent client's consumed-field decoding SHALL reject it without changing unrelated variant-field acceptance

### Requirement: Anthropic web tool caller restrictions
The Anthropic adapter SHALL validate and forward optional `allowedCallers` on all six supported web search and fetch versions as `allowed_callers`, preserving an empty array and omission. Only `direct`, `code_execution_20250825`, and `code_execution_20260120` SHALL be accepted. Invalid arrays or entries SHALL fail before backend I/O. Shared Vertex and Foundry conversion SHALL preserve this behavior without changing tool betas or other arguments.

#### Scenario: Direct caller restriction
- **WHEN** a web tool supplies `allowedCallers: ["direct"]`
- **THEN** the native request SHALL include `allowed_callers: ["direct"]`

#### Scenario: Empty and omitted callers
- **WHEN** allowed callers is an empty array or absent
- **THEN** the native field SHALL respectively be an empty array or absent

#### Scenario: Malformed caller restriction
- **WHEN** allowed callers is null, a scalar, or contains an unknown or non-string entry
- **THEN** the request SHALL fail with the existing invalid tool arguments error before HTTP
