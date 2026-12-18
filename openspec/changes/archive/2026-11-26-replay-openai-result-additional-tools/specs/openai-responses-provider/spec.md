## ADDED Requirements

### Requirement: OpenAI additional tools from function result history

A tool-role function result SHALL use its part-level `additionalTools` list to select registered tools. When at least one tool resolves, it SHALL emit one developer `additional_tools` item immediately after its `function_call_output`. Typed and raw options SHALL behave alike. Replay SHALL NOT change request-level tools or local execution eligibility.

#### Scenario: Active part namespace controls replay

- **WHEN** an Azure request has result-part options in both namespaces
- **THEN** an Azure list SHALL take precedence, including an explicitly empty list
- **AND** the OpenAI list SHALL be used only when that field is absent in the active namespace, including when the active namespace value itself is null

#### Scenario: Grouped parallel results preserve child positions

- **WHEN** a conversation or previous-response continuation groups a complete parallel result set
- **THEN** the single wrapper output SHALL be followed by one item for each child list that resolves to at least one definition, in child-index order
- **AND** later occurrences of those child parts SHALL NOT emit duplicate items

#### Scenario: Definitions have the result-history shape

- **WHEN** a participating result supplies definitions
- **THEN** the list SHALL accept function definitions with nonempty names and object parameters, custom definitions with nonempty names and optional text or regex/lark grammar formats, and namespace definitions with nonempty names, string descriptions and nonempty function-only child lists
- **AND** malformed definitions, unknown definition or format fields, and null lists SHALL fail locally before HTTP
- **AND** unrelated namespace fields SHALL NOT be validated by this option

#### Scenario: History selects but does not redefine tools

- **WHEN** a result selects a function, custom tool, or namespace registered by type and name for the current request
- **THEN** the adapter SHALL send the registered schema, description, and applicable flags or custom format, not the values supplied in history
- **AND** a namespace SHALL only contain eligible requested members, ordered as registered
- **AND** duplicate resolved definitions within the same item SHALL be emitted once

#### Scenario: Replay cannot expand the allowed tool set

- **WHEN** history selects a tool or namespace member that is unregistered, excluded by the requested `allowedTools` names, or restricted to particular callers
- **THEN** the adapter SHALL omit that selection, including omitting an entire namespace when `allowedTools` restricts the request
- **AND** it SHALL apply the request's tool-name mapping to the requested `allowedTools` names before checking standalone replay entries, independently of top-level tool-choice preparation
- **AND** it SHALL warn without emitting the omitted definition; unregistered names SHALL be reported together in a bounded warning
- **AND** conflicting function `strict` or `defer_loading` settings in history SHALL produce a warning and keep the registered values

#### Scenario: Other history paths do not apply the option

- **WHEN** the history converter emits a native non-function output, replays an assistant result, or skips an approval-linked denial
- **THEN** it SHALL NOT emit additional tools for that part
- **AND** it SHALL NOT read this option from an output's provider options
