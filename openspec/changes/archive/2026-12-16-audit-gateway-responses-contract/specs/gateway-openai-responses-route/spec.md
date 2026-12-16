## MODIFIED Requirements

### Requirement: Test host evidence

The route SHALL have tests through `ai-gateway/test/platformhost` that exercise the namespace and catalog routes with the official `openai-go` client, unary and streaming, a tool call and its continuation turn, a refused caller and a request that omits `store: false`. The scenarios SHALL use a fake provider backend, SHALL report as synthetic evidence, and SHALL NOT be presented as evidence of a real Codex client or a live provider.

#### Scenario: Official client completes a tool turn
- **WHEN** the official `openai-go` client sends a tool request and then its continuation through the test host
- **THEN** both turns SHALL end in `response.completed` and the client's accumulated response SHALL match the fake provider's output

#### Scenario: Missing store
- **WHEN** a request omits `store` or sets it to `true`
- **THEN** the response SHALL be a `400` Responses error document whose `param` is `store`

#### Scenario: Public route isolation
- **WHEN** the same host serves different configured model selections on the namespace and catalog Responses routes
- **THEN** the tests SHALL check the selected native request's model, credential and unary or streaming mode for each supported call
- **AND** the tests SHALL check that a caller refused by plugin policy, a request for a model available only on the other route, and a disallowed storage or request field cause no native request on either configured destination
