## MODIFIED Requirements

### Requirement: Required CI race-tests the Gateway stream path

Required source CI SHALL run the short tests with the Go race detector for the root module, the Gateway, and the provider and middleware modules on the Gateway stream path: anthropic, openai, openai-compatible, logger, prometheus and agentobservability. Each short-test package SHALL belong to exactly one parallel shard. The existing `race` check SHALL aggregate all shards. Go race tests SHALL NOT reuse test results.

#### Scenario: Data race in a stream-path module

- **WHEN** a short test in one of those modules triggers a data race
- **THEN** the race job SHALL fail and Gateway publication SHALL remain blocked

#### Scenario: Invalid package assignment

- **WHEN** a package in the short race inventory has no shard or appears in multiple shards
- **THEN** the coverage check SHALL fail

#### Scenario: Missing race shard result

- **WHEN** source validation is required and a race shard fails, is skipped, or is cancelled
- **THEN** the aggregate `race` check SHALL NOT succeed

#### Scenario: Narrative-only pull request

- **WHEN** a pull request is confidently classified as narrative-only
- **THEN** the `race` check SHALL report success without running race work
