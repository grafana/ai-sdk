## ADDED Requirements

### Requirement: Sharded required Gateway replay inventory

The harness SHALL discover a single required Gateway replay inventory containing every packaged ProviderWire matrix row, discovered recorded Chat and Messages inbound row, registered Responses success row and required Responses terminal row. The harness SHALL preserve row identity, client and request assertions, recorded fixture provenance, and Responses evidence checks across shards.

#### Scenario: Split an unchanged inventory

- **WHEN** the same inventory and timing hints are planned for the same shard count
- **THEN** assignment SHALL be deterministic and partition every row exactly once
- **AND** missed or stale timings SHALL NOT exclude a row or satisfy an execution requirement

#### Scenario: Merge a completed shard run

- **WHEN** the merger reads reports for a required replay run
- **THEN** it SHALL independently rediscover the expected inventory and require one matching report from each assigned shard for the candidate and run attempt
- **AND** it SHALL fail for missing, duplicate, foreign, misassigned, failed or uninvoked results or runner errors
- **AND** a report SHALL NOT satisfy a Responses row without the existing row or terminal evidence validation
