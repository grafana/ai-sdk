## MODIFIED Requirements

### Requirement: Runtime construction and limits
Runtime construction SHALL require a non-nil selector and positive stream idle and drain durations, and SHALL fail otherwise. Production SHALL use fixed defaults of 30 seconds idle and 1 second drain, which SHALL NOT be operator settings. The runtime SHALL accept a total inference budget. It SHALL NOT accept request, response, frame or part-count limits.

#### Scenario: Invalid construction
- **WHEN** the selector is nil, stream idle or drain time is non-positive, or the budget is negative
- **THEN** construction SHALL fail before any request is served

#### Scenario: Settings do not construct a handler
- **WHEN** the plugin validates its settings
- **THEN** validation SHALL NOT construct a runtime or an adapter, and no setting SHALL change the idle or drain duration

#### Scenario: Production and test budgets
- **WHEN** the Gateway constructs its production runtime
- **THEN** it SHALL supply the positive configured inference budget
- **AND** a test runtime with a zero budget SHALL use only the incoming deadline without adding one
