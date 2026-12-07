# gateway-caller-access Specification

## Purpose
Define how the Gateway turns the caller identity verified and delegated by the App Platform plugin host, together with the route namespace and the configured access mode, into configured-catalog or request-BYOK access, and which callers it refuses.

## Requirements

### Requirement: Verified delegated identity
The Gateway SHALL serve a route request only when the plugin host contract delivers a delegated access token whose signature, expiry, audience and namespace were verified against the platform's signing keys. The audience SHALL name the plugin ID or its API group, and the token namespace SHALL cover the route namespace. The Gateway SHALL have no unverified mode, and SHALL start idle, serving no route request, without a platform signing-key source.

#### Scenario: Token for another audience or namespace
- **WHEN** a delegated token names a different audience or a namespace that does not cover the route namespace
- **THEN** the request SHALL be refused before selection, catalog or provider work

#### Scenario: No signing-key source
- **WHEN** the plugin environment provides no platform signing-key source
- **THEN** the Gateway SHALL start idle without reading its settings, catalog or provider credentials, even when they are missing or invalid
- **AND** every route request SHALL be rejected without selection, catalog or provider work
- **AND** the plugin SHALL log that it is idle because no platform signing keys are configured

#### Scenario: Insecure authentication skipping without a signing-key source
- **WHEN** the plugin environment provides no platform signing-key source and requests insecure authentication skipping
- **THEN** the Gateway SHALL fail startup without serving inference

### Requirement: Explicit access mode
The Gateway SHALL require an explicit access mode, `cloud` or `self-hosted`, with no default. Startup SHALL fail when the mode is missing or unknown. Both modes SHALL accept the internal service allowlist.

#### Scenario: Missing access mode
- **WHEN** the Gateway starts without an access mode
- **THEN** startup SHALL fail with a secret-safe configuration error before serving requests

#### Scenario: Allowlist in self-hosted mode
- **WHEN** `self-hosted` mode is configured together with a valid internal service allowlist
- **THEN** startup SHALL succeed, and the allowlist SHALL apply as in `cloud` mode

### Requirement: Caller chain interpretation
The Gateway SHALL read the verified token's actor chain, ignoring the token's own top-level signer, which is the plugin host. The direct caller SHALL be the first actor, and its service identity SHALL be the one the platform signed for that hop. The identity actor SHALL be the innermost actor when it is a user or service account. Unsigned request data SHALL NOT contribute to either.

#### Scenario: Service calls on behalf of a user
- **WHEN** an internal service calls with an on-behalf-of token for a user, and the host delegates it to the plugin
- **THEN** the direct caller SHALL be that service and the identity actor SHALL be that user

#### Scenario: Caller is relayed through another service
- **WHEN** a service relays a token that an allowlisted service obtained
- **THEN** the direct caller SHALL be the relaying service, not the allowlisted one

### Requirement: Cloud mode access
In `cloud` mode, a request whose direct caller's service identity is on the internal allowlist SHALL receive configured-catalog access. Otherwise, a request whose identity actor is a user or service account SHALL receive request-BYOK access. Every other request SHALL be refused with the fixed permission error before selection, catalog or provider work.

#### Scenario: Allowlisted internal service
- **WHEN** the direct caller's service identity is on the allowlist, with or without an identity actor
- **THEN** the request SHALL use configured accounts, the catalog and configured discovery

#### Scenario: User or service account
- **WHEN** the direct caller is not allowlisted and the identity actor is a user or service account
- **THEN** the request SHALL use request-BYOK access and SHALL NOT reach configured accounts or the catalog

#### Scenario: Service without an allowlist entry or user
- **WHEN** the direct caller is not allowlisted and there is no user or service-account identity actor
- **THEN** the request SHALL be refused rather than granted BYOK or configured access

### Requirement: Self-hosted mode access
In `self-hosted` mode, a request whose direct caller's service identity is on the internal allowlist SHALL receive configured-catalog access. Otherwise, a request whose identity actor is a user or service account SHALL receive configured-catalog access. Request-BYOK controls SHALL be refused with the existing reserved provider-options refusal. Every other request SHALL be refused with the fixed permission error before selection, catalog or provider work.

#### Scenario: Service account in self-hosted mode
- **WHEN** a Grafana service account calls in `self-hosted` mode
- **THEN** the request SHALL use configured accounts, the catalog and configured discovery

#### Scenario: Allowlisted plugin calls as itself
- **WHEN** a plugin whose signed service identity is on the allowlist calls in `self-hosted` mode with no user or service-account identity actor
- **THEN** the request SHALL use configured accounts, the catalog and configured discovery

#### Scenario: Allowlisted plugin calls for a user
- **WHEN** an allowlisted plugin calls in `self-hosted` mode on behalf of a user
- **THEN** the request SHALL use configured accounts, the catalog and configured discovery, with the user as the identity actor

#### Scenario: BYOK controls in self-hosted mode
- **WHEN** a self-hosted caller sends `providerOptions.gateway.byok`
- **THEN** the request SHALL be refused before catalog resolution and SHALL NOT use the supplied keys

#### Scenario: No identity actor in self-hosted mode
- **WHEN** the verified token has no user or service-account identity actor and its direct caller is not on the allowlist
- **THEN** the request SHALL be refused

### Requirement: Internal service allowlist configuration
The internal allowlist SHALL be explicit Gateway configuration of nonempty, unique, comma-separated service identity names, with surrounding whitespace removed from each entry, matched exactly and case-sensitively against the direct caller's service identity, in either access mode. An empty allowlist SHALL grant configured access to no caller through the allowlist. Invalid entries SHALL fail startup.

#### Scenario: Empty allowlist
- **WHEN** the allowlist is empty
- **THEN** no request SHALL receive configured access through the allowlist; in `cloud` mode users and service accounts SHALL retain BYOK access, and in `self-hosted` mode they SHALL retain configured access

#### Scenario: Near-match identity
- **WHEN** a direct caller's service identity differs from an allowlisted name only by case or surrounding whitespace
- **THEN** the caller SHALL NOT receive configured access

### Requirement: Request content cannot change access
Request parameters, headers, provider options, model selectors and supplied provider keys SHALL NOT change the derived account access, caller attribution or tenant context. The existing configured and request-BYOK selection refusals SHALL apply unchanged to the access derived from identity and mode.

#### Scenario: Request tries to widen access
- **WHEN** a BYOK caller selects a configured alias, or a configured caller sends BYOK controls
- **THEN** the existing selection refusal for the derived access SHALL apply before catalog or provider I/O

### Requirement: Route namespace tenant context
The tenant context for attribution SHALL be the route namespace the platform authorized. The Gateway SHALL NOT derive a tenant from request headers or bodies and SHALL accept any namespace the platform authorizes, including single-tenant namespaces.

#### Scenario: Wildcard internal token
- **WHEN** an internal caller's delegated token covers all namespaces and the route names one namespace
- **THEN** attribution SHALL use the route namespace

#### Scenario: Header names another tenant
- **WHEN** a request supplies an `X-Scope-OrgID` or another tenant header naming a different namespace
- **THEN** the header SHALL be ignored for access and attribution

### Requirement: Verified caller attribution
Every served request SHALL carry a private verified caller: access class, route namespace, direct caller's service identity and identity actor's typed UID (`user:<uid>` or `service-account:<uid>`), each when present. Emitted caller-service attribution SHALL be the direct caller's service identity for allowlisted configured access and for catalog access, and omitted otherwise. UIDs follow caller identity attribution; other claims SHALL NOT enter logs, metrics, exports or provider requests.

#### Scenario: Non-configured call is observed
- **WHEN** a BYOK or relayed request, or a `self-hosted` request whose direct caller is not on the allowlist, on a namespace route is logged and exported
- **THEN** observations SHALL carry no caller-service value, even when the direct caller has a service identity

#### Scenario: Internal call on behalf of a user is observed
- **WHEN** an allowlisted service's call for a user is logged and exported, in either mode
- **THEN** observations SHALL carry the service identity, the namespace and the user's typed UID, and no other user claim SHALL appear in logs, metrics or exports

#### Scenario: Catalog call is observed
- **WHEN** an access policy's catalog call, alone or on behalf of a user, is logged and exported
- **THEN** observations SHALL carry its service identity, namespace and catalog name, the user's typed UID when it acts for one, and no other user claim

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

### Requirement: Caller identity attribution
The identity actor's typed UID SHALL be available to every extension, operator and tenant, and SHALL be emitted as the caller identity in Gateway logs and Agent Observability generation metadata for every selection source. It SHALL NOT become a metric label and SHALL NOT enter provider request headers, bodies or options.

#### Scenario: User's BYOK call
- **WHEN** a user calls with request BYOK
- **THEN** the call's model log records and Agent Observability generation SHALL carry `user:<uid>`, and no metric label or provider request SHALL contain it

#### Scenario: Self-hosted service account
- **WHEN** a service account calls a configured model in `self-hosted` mode
- **THEN** the call's logs and generation SHALL carry `service-account:<uid>`, and no caller-service value

#### Scenario: Internal service without a user
- **WHEN** an allowlisted service calls for itself
- **THEN** no caller identity SHALL be emitted

### Requirement: Key route access
On a coding-agent key route, the Gateway SHALL grant `key-management` access to a verified caller whose token namespace covers the route namespace and whose identity actor is a user, unless the direct caller's service identity is on the internal allowlist. It SHALL refuse every other caller with the fixed permission error. `access_mode` SHALL NOT apply.

#### Scenario: User
- **WHEN** a user calls a key route in either access mode
- **THEN** the request SHALL receive `key-management` access with the user's typed UID as the caller identity

#### Scenario: Non-user
- **WHEN** a service account, an anonymous viewer or a service acting alone calls a key route
- **THEN** the request SHALL be refused before any Grafana call

### Requirement: Catalog route access
On a catalog route, the Gateway SHALL grant `catalog` access to a verified caller whose token namespace covers the route namespace, when its identity actor is a user or service account, or when it is a service acting alone: its actor chain holds only services. It SHALL refuse every other caller with the fixed permission error. `access_mode` and the internal allowlist SHALL NOT apply, and Grafana's declared checks SHALL decide who may invoke.

#### Scenario: User or service account
- **WHEN** a user session or a service account token calls a catalog route in either access mode
- **THEN** the request SHALL get `catalog` access, with the identity actor as the private caller identity

#### Scenario: Access policy alone
- **WHEN** an access-policy token with no user calls a catalog route
- **THEN** the request SHALL get `catalog` access, attributed to the access policy's service identity

#### Scenario: Access policy acting for a user
- **WHEN** an access policy calls on behalf of a user
- **THEN** the request SHALL get `catalog` access, attributed to the service identity, with the user as the private caller identity

#### Scenario: Token for another namespace
- **WHEN** the token's namespace does not cover the route namespace
- **THEN** the request SHALL be refused with the permission document, without reading the body

#### Scenario: Anonymous viewer
- **WHEN** an anonymous session calls a catalog route, directly or relayed by a service
- **THEN** the request SHALL be refused

#### Scenario: Anonymous caller allowed by Grafana's declared check
- **WHEN** Grafana's declared check allows an anonymous caller on a catalog route
- **THEN** the plugin SHALL still refuse it with the permission document, because catalog calls spend the stack's own provider keys and an anonymous caller cannot be attributed

### Requirement: Catalog access selects only its parent catalog
`catalog` access SHALL select and list only the route's parent catalog. It SHALL NOT reach the operator catalog, operator provider keys, BYOK accounts or another catalog, and a namespace route SHALL never grant `catalog` access.

#### Scenario: Model only in the operator catalog
- **WHEN** a catalog route caller requests a model the operator catalog defines and the parent catalog does not
- **THEN** the call SHALL fail with the model not found document, with zero provider requests

#### Scenario: Catalog caller on a namespace route
- **WHEN** the same caller calls a namespace route
- **THEN** the access decision SHALL follow the access mode exactly as without catalog routes
