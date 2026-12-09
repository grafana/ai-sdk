## ADDED Requirements

### Requirement: Shared Gateway row execution contract

Gateway conformance SHALL select executable rows by identity and record invocation, native request checks and SDK outcome checks without conflating their results. Row execution SHALL preserve first failure and shall not turn an uninvoked client or missing report into a pass.

#### Scenario: Parallel tool correlation across protocols

- **WHEN** a recorded parallel-tool case is selected for ProviderWire, Chat Completions, or Messages
- **THEN** each client SHALL be checked against that protocol's independent native request sequence and SDK outcome reference
- **AND** continuation requests SHALL retain the IDs observed by the client and the scenario's result ordering
- **AND** ProviderWire SHALL use the SDK's own tool execution loop

#### Scenario: Isolated selection

- **WHEN** a single lane or row is selected
- **THEN** selecting and running it SHALL NOT require preparation or discovery of unselected lanes
- **AND** the run SHALL NOT be reported as verification of an unselected lane

#### Scenario: Invalid evidence

- **WHEN** there is a wrong tool result ID, a missing or extra native request, or no client invocation
- **THEN** a successful SDK result or host startup SHALL NOT make the row pass
