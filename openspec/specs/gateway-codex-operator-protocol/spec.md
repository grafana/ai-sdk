# gateway-codex-operator-protocol Specification

## Purpose

Define the local operator safety gates and evidence for one pinned Codex read,
edit, and interruption workflow on the mounted Responses API. Keep offline
oracle results separate from authentic client execution and compatibility.

## Requirements

### Requirement: Codex offline evidence is not client execution

The operator tooling SHALL identify the exact pinned stock Codex release and
distinguish product documentation, official SDK conformance, synthetic
oracle tests, and actual stock-client execution. Without a reviewed exact
tool restriction and local-only isolation path, the tooling SHALL NOT start
the task process or install a client, and SHALL report not executed.

#### Scenario: Operator checks a blocked profile offline

- **WHEN** an operator selects a Codex proof protocol by exact row or explicitly
  selects the agent lane
- **THEN** the tooling SHALL report the pinned client identity and a fixed
  non-invoked result with no client artifact
- **AND** the rows SHALL be absent from the default conformance selection
- **AND** it SHALL NOT admit a compatibility evidence row, contact external
  services, accept a binary/profile override, or read an operator's home

### Requirement: Codex tool proof uses independent boundaries

The read/edit protocol SHALL independently verify the public Responses exchange,
scripted native exchange, and final file result in a fresh private workspace.

#### Scenario: The confined tool workflow completes

- **WHEN** each authorized streaming Responses POST has one native request
- **THEN** both boundaries SHALL witness the exact endpoints, credential roles,
  models, harmless function declarations and terminal Responses events
- **AND** the read marker SHALL NOT be disclosed outside the matching tool
  results in the checked protocol
- **AND** the read and edit call IDs SHALL match their ordered results, the
  pre-edit checkpoint SHALL match the original bytes, and the designated file
  SHALL contain exactly the expected bytes after a completed task

#### Scenario: Continuation or disk evidence is missing

- **WHEN** the continuation refers to an item ID, a different call ID, or an
  incorrect marker, or the edit is reported but not present on disk
- **THEN** the oracle SHALL refuse the observation without printing raw data

### Requirement: Codex interruption proof distinguishes retry domains

The interruption control SHALL require a public text delta while the native
stream is held, delivery of an explicit client interrupt, a premature native
disconnect before the mounted deadline and hold release, an interrupt-specific
reap and a quiet observation period. It SHALL require zero terminal events and
an unchanged fixture and bound public attempts, native attempts per public
POST, bytes and time.

#### Scenario: An extra attempt or normal completion is observed

- **WHEN** the client resends, the Gateway makes a second native request, a
  terminal event appears, or the causal interruption observations are absent
- **THEN** the control SHALL reject and distinguish the public and native
  request domains without reporting a successful interruption
