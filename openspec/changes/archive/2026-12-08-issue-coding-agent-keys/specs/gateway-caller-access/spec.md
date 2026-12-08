## MODIFIED Requirements

### Requirement: No Gateway-specific role
Access to the namespace inference and discovery routes SHALL NOT require a Gateway-specific Grafana role or route access check beyond platform authentication, plugin app access and namespace authorization. Gateway manifest roles SHALL grant permissions on Gateway kinds and their catalog routes only, never on those namespace routes. The coding-agent key routes are the exception: they declare the catalog invoke check and are decided for users only, as `gateway-coding-agent-keys` specifies.

#### Scenario: Viewer calls with own keys in cloud mode
- **WHEN** an authenticated stack user with no Gateway-specific role sends a BYOK request in `cloud` mode
- **THEN** the request SHALL be served subject to BYOK validation

#### Scenario: Catalog roles do not gate the namespace routes
- **WHEN** a caller without `aigateway:catalogreader`, `aigateway:catalogwriter` or `aigateway:modelinvoker` calls a namespace route
- **THEN** the access decision SHALL be the same as for a caller holding them

#### Scenario: Middleware roles do not gate the namespace routes
- **WHEN** a caller without `aigateway:middlewarereader` or `aigateway:middlewarewriter` calls a namespace route
- **THEN** the access decision SHALL be the same as for a caller holding them

## ADDED Requirements

### Requirement: Key route access
On a coding-agent key route, the Gateway SHALL grant `key-management` access to a verified caller whose token namespace covers the route namespace and whose identity actor is a user, unless the direct caller's service identity is on the internal allowlist. It SHALL refuse every other caller with the fixed permission error. `access_mode` SHALL NOT apply.

#### Scenario: User
- **WHEN** a user calls a key route in either access mode
- **THEN** the request SHALL receive `key-management` access with the user's typed UID as the caller identity

#### Scenario: Non-user
- **WHEN** a service account, an anonymous viewer or a service acting alone calls a key route
- **THEN** the request SHALL be refused before any Grafana call
