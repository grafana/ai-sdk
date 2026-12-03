## ADDED Requirements

### Requirement: Service-authenticated AgentO11y settings discovery

The AgentO11y adapter SHALL read only the settings singleton for an authorized Cloud stack. It SHALL exchange a service credential for the requested namespace and the AgentO11y audience. It SHALL use the host-configured signer and verified TLS router and SHALL refuse redirects. An enabled response SHALL match the authorized namespace's stack ID in both identity fields. Each configured destination SHALL use a trusted HTTPS origin and the corresponding signal's ingestion identity and host-provided credential reference and version. Missing references SHALL omit the affected signal. These decisions SHALL apply only to the signals configured for this source.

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
