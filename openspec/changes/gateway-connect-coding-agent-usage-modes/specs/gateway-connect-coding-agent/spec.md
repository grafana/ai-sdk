## ADDED Requirements

### Requirement: Cloud coding-agent usage tracking recipes

The page SHALL default to Gateway recording for Grafana Cloud where Agent Observability is enabled, and SHALL offer agento11y CLI recording only for supported agent pairs and catalogs that allow client observability opt-out. It SHALL NOT run inference or claim it verified telemetry delivery.

#### Scenario: Gateway recording

- **WHEN** the page knows the Agent Observability app is enabled on a Cloud stack and can generate a recipe for the selected agent and catalog
- **THEN** the default recipe SHALL include `X-Grafana-Coding-Agent-Capture: gateway` in the agent's native configuration
- **AND** Pi SHALL also receive `X-Grafana-Coding-Agent: pi`, `compat.sendSessionAffinityHeaders: true`, and `compat.sessionAffinityFormat: "openai-nosession"`
- **AND** the page SHALL say no installation is needed and warn that any installed capture must be disabled to avoid recording twice

#### Scenario: Client recording is permitted

- **WHEN** Cloud usage tracking is available, the agent pair is supported, and `spec.allowClientObservabilityOptOut` is absent or true
- **THEN** the page SHALL offer agento11y CLI mode
- **AND** when selected, the recipe SHALL instead include `X-Grafana-Coding-Agent-Capture: cli`, keep the same Gateway URL, models, and key, and explain the same-stack CLI setup, login, and agent-specific launcher
- **AND** the page SHALL NOT accept or handle a Sigil token

#### Scenario: Client recording is not permitted

- **WHEN** the selected catalog has `spec.allowClientObservabilityOptOut` set to false or the selected agent pair does not support CLI recording
- **THEN** the page SHALL offer only Gateway recording where usage tracking is available

#### Scenario: User changes agent or catalog

- **WHEN** the user switches agent or catalog
- **THEN** the page SHALL reset the recording selection to the default without changing the credential

#### Scenario: Usage tracking is unavailable

- **WHEN** the stack is self-hosted or the Agent Observability app is not confirmed enabled
- **THEN** the page SHALL show no usage tracking modes and SHALL omit the tracking headers and Pi compatibility additions
- **AND** the existing manual model paths SHALL remain unchanged when OpenCode or Pi cannot generate a recipe
