# Spec Delta

## MODIFIED Requirements

### Requirement: Plugin health reporting
The plugin health check SHALL be served only after configuration, the catalog, telemetry and request handlers are constructed, or after the Gateway started idle without a platform signing-key source; construction failure SHALL end startup instead. Health results SHALL use fixed messages without configuration values, endpoints or credentials.

#### Scenario: Health after successful startup
- **WHEN** the host checks plugin health after startup completes without an access token or with a verified token covering the requested namespace
- **THEN** the result SHALL be healthy with a fixed message

#### Scenario: Health of an idle Gateway
- **WHEN** the host checks the health of a Gateway that started idle without sending an access token
- **THEN** the result SHALL be healthy with a fixed message

#### Scenario: Unverifiable or out-of-scope health token
- **WHEN** a plugin protocol v2 health request carries an access token that cannot be verified or does not cover the requested namespace
- **THEN** the Gateway SHALL refuse the request without reporting healthy or disclosing the token
- **AND** an idle Gateway SHALL refuse the token-bearing request because no verifier is configured, even if the token was issued by the host

### Requirement: Public composition entrypoint
A public Go package in the Gateway module SHALL expose one entrypoint that runs the plugin backend from an options value. The entrypoint SHALL own the plugin runtime, the plugin ID, the platform authenticator, the process logger, environment and metrics registerer, the app provider callback that receives the host's API access configuration, the lifecycle events and the final flush. Options SHALL NOT override any of them.

#### Scenario: Shipped main is a thin caller
- **WHEN** the shipped plugin backend starts
- **THEN** its `main` SHALL only call the entrypoint with the shipped extension definitions and no mandatory extension, and exit non-zero when the entrypoint reports failure
- **AND** startup, idle, health, lifecycle events, final flush and exit behavior SHALL be unchanged

#### Scenario: Distribution compiled from another module
- **WHEN** a Go module outside the Gateway module imports the package and calls the entrypoint with zero options, or with an extension it defines
- **THEN** it SHALL compile without importing any Gateway internal package

#### Scenario: Distribution keeps the plugin identity
- **WHEN** any distribution runs the entrypoint
- **THEN** the plugin SHALL identify as the plugin ID declared in the plugin metadata and verify delegated tokens with the same authenticator as the shipped backend

#### Scenario: No implicit registration
- **WHEN** a distribution imports the package
- **THEN** importing SHALL register nothing; behavior SHALL depend only on the options passed to the entrypoint and the host environment

#### Scenario: Ambient App runner selection
- **WHEN** the environment includes an App SDK runner-selection value outside the Gateway's configuration contract
- **THEN** it SHALL NOT change the Gateway's runner selection or prevent an otherwise valid startup

## ADDED Requirements

### Requirement: Idle legacy protocol token refusal
An idle Gateway SHALL refuse token-bearing plugin protocol v2 requests before invoking their handlers. It SHALL NOT use a presented token as an unverified identity or continue under the plugin's identity.

#### Scenario: Legacy call with no verifier
- **WHEN** an idle Gateway receives a plugin protocol v2 request with an access token
- **THEN** the request SHALL fail authentication without logging or returning the token
