## MODIFIED Requirements

### Requirement: No Gateway-specific role
Namespace-level inference and model discovery routes SHALL NOT require a Gateway-specific role or route access check beyond platform authentication, plugin app access and namespace authorization. The separate coding-agent key management route SHALL require the declared catalog invoke check and a verified user identity.

#### Scenario: Viewer calls with own keys in cloud mode
- **WHEN** an authenticated stack user with no Gateway-specific role sends a BYOK request in `cloud` mode
- **THEN** the request SHALL be served subject to BYOK validation

#### Scenario: Catalog roles do not gate the namespace routes
- **WHEN** a caller without `aigateway:catalogreader`, `aigateway:catalogwriter` or `aigateway:modelinvoker` calls a namespace-level inference or model discovery route
- **THEN** the access decision SHALL be the same as for a caller holding them

#### Scenario: Middleware roles do not gate the namespace routes
- **WHEN** a caller without `aigateway:middlewarereader` or `aigateway:middlewarewriter` calls a namespace-level inference or model discovery route
- **THEN** the access decision SHALL be the same as for a caller holding them
