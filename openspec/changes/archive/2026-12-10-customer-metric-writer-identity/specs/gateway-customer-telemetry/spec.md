## ADDED Requirements

### Requirement: Customer metric writer identity

Each customer MeterProvider SHALL export cumulative metrics with exactly two resource attributes, `service.name` set to `grafana-ai-gateway` and `service.instance.id` set to a random UUIDv4 generated at provider construction. These values SHALL remain stable through the final flush. The exporter SHALL exclude process environment attributes.

#### Scenario: Multiple writers serve one destination

- **WHEN** two replicas, or a replacement provider and its retiring predecessor, export the same instrument and dimensions to one customer destination
- **THEN** the providers use distinct writer IDs so their cumulative streams can be queried separately and their rates aggregated across writers

#### Scenario: Provider resumes after idle eviction

- **WHEN** a stack resumes recording after its previous metric provider was evicted
- **THEN** the new provider uses a fresh UUID for its observations
