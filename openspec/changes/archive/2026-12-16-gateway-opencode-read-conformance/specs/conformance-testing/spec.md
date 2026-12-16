## ADDED Requirements

### Requirement: Explicit stock OpenCode profile

The Gateway compatibility harness SHALL register `agent/chat-read-marker/opencode`
as an opt-in profile for stock OpenCode 2.5.1 Linux arm64 via mounted catalog
Chat Completions. It SHALL leave the default suite unchanged. The row SHALL
remain not-executed until the verified stock client and an approved confined
launcher are available.

#### Scenario: Prepare the profile

- **WHEN** the exact OpenCode read-marker row is selected and approved launch prerequisites are available
- **THEN** it SHALL use the native OpenAI-compatible OpenCode provider with one explicit model and the row's loopback catalog base
- **AND** use only the scoped ephemeral Gateway bearer token provided to that isolated attempt
- **AND** require a verified stock artifact and restrictive fresh workspace, home and network before launch
- **AND** not run model discovery, interactive setup or account fallback

#### Scenario: Prerequisite unavailable

- **WHEN** the approved runtime, verified stock client or required isolation is unavailable
- **THEN** the selected row SHALL report not-executed and SHALL NOT pass or substitute a simulated client

### Requirement: Original-ID OpenCode read continuation

The profile SHALL require both native boundary evidence and actual CLI
outcome evidence. It SHALL NOT treat a CLI text reply or process exit alone as
a completed read.

#### Scenario: Real client returns the file marker

- **WHEN** the isolated stock client receives a streamed call to its advertised read tool
- **THEN** the mounted route and scripted native backend SHALL observe the continuation under the original call ID with the marker written only in the workspace file
- **AND** the client SHALL report the completed read and successful terminal outcome with a normal exit
- **AND** unexpected requests, incomplete evidence or failed cleanup SHALL prevent a pass

#### Scenario: Deliberate mismatch is rejected

- **WHEN** a fresh negative attempt reads a seeded decoy instead of the expected marker and continues under the original call ID
- **THEN** the native checkpoint SHALL reject the continuation before opening a response stream and SHALL NOT produce a normal terminal reply
- **AND** the negative control SHALL qualify only if the native tool result contains the seeded decoy in the pinned OpenCode Read output, with neither marker present elsewhere in the request
- **AND** the report SHALL retain no raw client output, credentials, workspace contents or session data
