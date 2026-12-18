## ADDED Requirements

### Requirement: Customer metric writer identity

Customer metrics SHALL expose only `service.name=grafana-ai-gateway` and a UUIDv4 `service.instance.id` as resource attributes. Each ID SHALL belong to at most one live writer through its final flush. Reuse SHALL require an identical authorized target, confirmed idle shutdown and a later timestamp. A delivery SHALL retain at most 64 idle IDs for reuse within 12 hours, with no more than one per stack.

#### Scenario: Concurrent replicas or draining providers

- **WHEN** providers for the same stack and destination overlap
- **THEN** each exports a distinct stable writer ID, independent of ambient resource configuration

#### Scenario: Returning stack

- **WHEN** a cleanly closed writer finished at zero with no failed exports and its ID remains available
- **THEN** a successor for the same stack, signal, endpoint, ingestion identity and credential reference may exclusively take the ID after reauthorization
- **AND** it starts with fresh metric state

### Requirement: Customer metric idle resets

The Gateway SHALL send an explicit zero before the first measurement of each series. It SHALL start a new cumulative sequence at zero on the first collection with no change since a confirmed nonzero export. Counters and histogram observations SHALL reset independently per dimension set.

#### Scenario: Quiet series alongside a busy series

- **WHEN** one operation has no new observations and another continues
- **THEN** the quiet series resets its count, sum and all buckets together and the busy series continues accumulating
- **AND** resumed values exclude all observations from before the reset

#### Scenario: Export rejected or unconfirmed

- **WHEN** a baseline, measurement or reset fails delivery
- **THEN** the failed export does not advance the acknowledged measurement count or permit writer reuse
- **AND** subsequent authorized collections preserve unacknowledged increments and confirm any pending zero before new values
