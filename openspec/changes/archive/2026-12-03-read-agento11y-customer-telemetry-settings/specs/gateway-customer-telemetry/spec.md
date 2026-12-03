## ADDED Requirements

### Requirement: Service-authenticated AgentO11y settings discovery

The adapter SHALL read the authorized stack's AgentO11y settings singleton with a service token scoped to its namespace and the AgentO11y audience. It SHALL use a host-configured signer and verified TLS router and refuse redirects. Enabled settings SHALL match both stack IDs. Each configured signal SHALL require a trusted HTTPS origin, its own ingestion identity, and a versioned write reference from the host. Missing references SHALL omit that signal.

#### Scenario: Enabled settings with host-provided references

- **WHEN** the authorized stack's enabled settings supply matching identities and validated origins
- **THEN** the resolver supplies separate destination and policy snapshots with a common validity deadline
- **AND** only signals with a host-supplied reference can be recorded under the existing service policy and capture profile

#### Scenario: Missing or failed settings reads

- **WHEN** the singleton is explicitly disabled, verified missing, refused, or invalid
- **THEN** the resolver preserves those distinctions and the controller revokes superseded delivery authority
- **AND** transient failures may preserve valid prior observations only until their original expiry

### Requirement: Publication from a paired observation

For a paired source, the cache SHALL deduplicate lookups per authorized stack and publish both components under its existing update lock before releasing waiters. It SHALL retain timeout, expiry and idle eviction behavior. An older, timed-out completion SHALL NOT restore previously superseded authority.

#### Scenario: Settings change while requests share discovery

- **WHEN** concurrent requests or background maintenance trigger a due paired lookup
- **THEN** one lookup supplies destination and policy values for their shared observation
- **AND** the controller applies the pair in acceptance order without an intermediate publication that mixes observations

#### Scenario: Discovery adapter is available for composition

- **WHEN** the Gateway runs its current production routes
- **THEN** those routes do not instantiate customer delivery merely because the resolver exists
