## ADDED Requirements

### Requirement: Stack catalog selection measurements

Customer recording SHALL count one logical invocation per observed stack catalog selection sequence, one attempt per candidate decision and one fallback invocation if a second candidate was reached. Counters SHALL include the bounded routed position and fixed decision class. The generation SHALL identify the selected candidate when available. The recording SHALL use the existing per-stack signal policies, omit provider keys and free-form content, and preserve operator behavior.

#### Scenario: Primary succeeds after a transport retry

- **WHEN** the first candidate retries internally and returns a result
- **THEN** the receiver observes one call, one selected candidate decision at position one, and zero fallback calls

#### Scenario: Fallback succeeds or exhausts its candidates

- **WHEN** the primary fails and a second candidate is tried
- **THEN** each candidate contributes one attempt, the call and fallback counters count the invocation once at the terminal position, and only a selected decision has serving attribution

#### Scenario: Stream fails after selection

- **WHEN** a stream fails after the fallback chain has committed to a candidate
- **THEN** the selected candidate retains serving attribution and the late failure creates no additional candidate or fallback measurement

#### Scenario: Isolation and exclusion

- **WHEN** eligible and disabled stacks send catalog and ordinary requests
- **THEN** each eligible stack receives only its own catalog counters and approved generation fields, ordinary calls omit catalog signals, and operator dimensions retain their existing policy
