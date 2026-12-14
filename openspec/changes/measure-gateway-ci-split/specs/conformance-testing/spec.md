## ADDED Requirements

### Requirement: Isolated timing comparison preserves Gateway conformance

An opt-in Gateway CI timing comparison SHALL run the same pinned candidate and both complete Gateway lanes in each arm, retaining direct conformance and independently validating exact same-run evidence. It SHALL vary scheduling, not candidate build or replay behavior. It SHALL NOT change required production statuses or publish raw provider bodies.

#### Scenario: Serial and split timings are eligible to compare

- **WHEN** both arms execute the fixed candidate with matching runner and runtime inputs
- **THEN** each arm requires direct conformance, the complete packaged inventory and the complete recorded inbound inventory
- **AND** the serial arm runs both Gateway lanes in one job while the split arm makes both jobs independently eligible after classification

#### Scenario: Evidence is incomplete or not attributable

- **WHEN** required job success, candidate identity, full inventory, invoked rows or corresponding lane evidence cannot be established
- **THEN** the trial aggregate fails and the arm is not a successful timing observation

#### Scenario: Production events remain independent of the experiment

- **WHEN** a normal main push, pull request or merge-group event occurs
- **THEN** it does not start the trial and its production CI and selection policy remain unchanged
