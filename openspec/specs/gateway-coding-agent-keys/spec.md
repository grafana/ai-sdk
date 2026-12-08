# gateway-coding-agent-keys Specification

## Purpose
Let a signed-in user who can already call stored catalogs create, list and revoke their own coding-agent keys: Grafana service account tokens that carry only the model invoker permissions and app access to the Gateway plugin. The Gateway issues them through the plugin's own managed credentials, keeps its delegation boundary narrow, and never stores or logs a token.

## Requirements

### Requirement: Key routes under the Gateway API
The Gateway SHALL serve three namespace routes. `POST {prefix}/coding-agent-keys` SHALL create a key from a JSON body with a required `agent` and an optional `expiresInDays`. `GET {prefix}/coding-agent-keys` SHALL list the caller's keys. `DELETE {prefix}/coding-agent-keys/{id}` SHALL revoke one. The committed manifest SHALL declare, on every operation, the access check that catalog inference uses: the `get` verb on the `messages` subresource of `modelcatalogs`, with no parent object, so that Grafana refuses a caller without the model invoker permission before the Gateway runs.

#### Scenario: Caller without invoke access
- **WHEN** a caller without the model invoker permission calls a key route
- **THEN** Grafana SHALL refuse it before the plugin runs, and the Gateway SHALL create, read and change nothing

#### Scenario: Route table matches the manifest
- **WHEN** the route table and the committed manifest are compared
- **THEN** they SHALL declare the same three operations, and each manifest operation SHALL declare the `modelcatalogs` `messages` `get` check

### Requirement: Only users manage keys
The Gateway SHALL accept a key route request only when the token namespace covers the route namespace and the identity actor is a user. It SHALL refuse service accounts, including the keys it issues, anonymous viewers, services acting alone and every caller whose direct caller is on the internal service allowlist, with a fixed forbidden document and before any Grafana call. The access mode SHALL NOT apply. The access decision SHALL be observed under the closed class `key-management`.

#### Scenario: Service account calls
- **WHEN** a service account, whose token holds the model invoker permission, calls a key route
- **THEN** the request SHALL be refused with a `403` `forbidden` document, and no Grafana call SHALL be made

#### Scenario: Anonymous or service caller
- **WHEN** an anonymous viewer, an access policy alone, or an allowlisted service acting for a user calls a key route
- **THEN** the request SHALL be refused in the same way

### Requirement: Account for each user and agent
A key SHALL be a token of a service account that the Gateway names `coding-agent-<agent>-<user UID>`. The agent SHALL be one of the closed set `claude-code`, `opencode`, `pi` and `codex`, matched exactly, and no agent ID SHALL be a hyphen-delimited prefix of another. The user UID SHALL be the verified identity actor's UID and SHALL contain only letters, digits, hyphens and underscores, up to 40 of them. Nothing else in a request SHALL contribute to the name.

#### Scenario: Names are exact
- **WHEN** two different pairs of agent and user UID are named
- **THEN** their account names SHALL differ

#### Scenario: Unknown agent
- **WHEN** a request names an agent outside the set, or in another case
- **THEN** it SHALL be refused as invalid before any Grafana call

### Requirement: Account shape and verification before each token
The Gateway SHALL create the service account with the basic role `None`, and SHALL hold it to exactly two directly assigned roles: the model invoker role and a Gateway-only role that holds only the app access permission for the Gateway plugin. It SHALL set the roles with one assignment that replaces the account's role set. Immediately before it creates a token, it SHALL verify that the account has exactly the derived name, the basic role `None`, no disabled state, no app-managed state and exactly those two roles. It SHALL refuse an account that fails, and SHALL check the name, the basic role, the enabled state and the app-managed state before it changes the account's roles, so that a refused account is left exactly as it is. A key SHALL therefore hold no basic role and no permission beyond the model invoker permissions and app access to the Gateway plugin. App access opens the whole plugin API, so a key can also reach the plugin's namespace routes and the settings reads that any caller with app access reaches.

#### Scenario: New account
- **WHEN** a user creates the first key for an agent
- **THEN** the account SHALL have the basic role `None` and exactly the two roles, and the token SHALL work for catalog inference

#### Scenario: Account changed by an administrator
- **WHEN** the account has a basic role other than `None`, is disabled, or is managed for an app
- **THEN** no token SHALL be created, the account and its roles SHALL be left as they are, no role assignment SHALL be attempted, and the user SHALL get a `409` `account_unusable` document

#### Scenario: Name conflict
- **WHEN** Grafana refuses to create the account because another account has the same login
- **THEN** the user SHALL get the same `409` `account_unusable` document and nothing SHALL be created

#### Scenario: Extra or missing roles
- **WHEN** the account holds other roles, or lacks one of the two
- **THEN** the Gateway SHALL restore exactly the two roles before it creates a token, and SHALL refuse the request if it cannot

#### Scenario: Catalog writes and other permissions
- **WHEN** a key is used for a catalog write or for an API that needs a permission outside the invoker permissions and app access
- **THEN** Grafana SHALL refuse it

### Requirement: Tokens are returned once and never stored
The create request SHALL have the media type `application/json`, or the Gateway SHALL answer `415` before any Grafana call. The create response SHALL carry the token once. The Gateway SHALL NOT store it, log it, put it in an audit record, a metric or an error, and SHALL NOT return it from the list route. Responses of the key routes SHALL be marked `Cache-Control: no-store`.

#### Scenario: Token handling
- **WHEN** a key is created, listed and revoked
- **THEN** the token SHALL appear only in the create response, and no log, metric or later response SHALL contain it

### Requirement: Users manage only their own keys
List and revoke SHALL consider only the service accounts whose names are derived from the caller's own UID, found by exact name. The Gateway SHALL NOT accept a service account ID from a caller and SHALL revoke a token ID only when it is among the tokens of one of those accounts, so that another user's key, an unrelated account's token and an unknown ID are all answered as not found, with nothing deleted. A user whose UID is a prefix or suffix of another's SHALL NOT see the other's keys.

#### Scenario: Another user's key
- **WHEN** a user revokes the ID of a key that belongs to another user
- **THEN** the answer SHALL be `404` `not_found` and the key SHALL still work

#### Scenario: Revoked key
- **WHEN** a user revokes their own key
- **THEN** Grafana SHALL refuse the token afterwards, and the key SHALL no longer be listed

#### Scenario: Listing
- **WHEN** a user lists their keys
- **THEN** each SHALL show its ID, agent, creation time, last use where Grafana reports it, and expiry, newest first, without its token

### Requirement: One organization
The Gateway SHALL issue keys only in the organization of the Grafana credentials it holds. With the plugin's managed service account, the route namespace SHALL resolve to that account's organization; with an access policy, it SHALL be a stack namespace the token exchange serves. For any other namespace the Gateway SHALL send no credential with the request and make no change, apart from the one-time lookup of the managed account's own organization, and SHALL answer create and revoke with `403` `forbidden` and list with creation unavailable for that reason.

#### Scenario: Other organization
- **WHEN** a user in another organization's namespace calls a key route
- **THEN** no service account SHALL be created or read, and no credential SHALL be sent for it

### Requirement: Named limits
The Gateway SHALL cap live keys at five per user and agent, counting tokens that have neither expired nor been revoked, and SHALL answer the next creation with `409` `key_limit`. It SHALL allow each user ten creation attempts per hour in one Gateway process, counting failed attempts, and SHALL answer more with `429` `rate_limited` and `Retry-After`. It SHALL serialize creations for one user and agent within a process, so that concurrent requests stay within the cap. The cap, the serialization and the creation limit SHALL be per Gateway process and best effort, and the documentation SHALL say so. A full table of tracked users SHALL forget the oldest user rather than refuse another. A key SHALL not expire unless the user chooses an expiry of 1 to 365 whole days.

#### Scenario: Key cap
- **WHEN** a user holds five live keys for an agent and creates another
- **THEN** the creation SHALL be refused and no token SHALL be created

#### Scenario: Expired keys do not count
- **WHEN** some of the user's tokens have expired or been revoked
- **THEN** they SHALL NOT count toward the cap

#### Scenario: Expiry outside the range
- **WHEN** `expiresInDays` is below 1, above 365 or not a whole number
- **THEN** the request SHALL be refused as invalid before any Grafana call

### Requirement: Grafana's expiry limits are surfaced
When Grafana refuses a token with a `400` whose message names the token's expiration, because of its instance limits on token lifetime, the Gateway SHALL answer `400` `expiry_refused` with Grafana's own message, whether Grafana words it as JSON or as short plain text. Any other Grafana refusal of a token SHALL NOT be reported as an expiry refusal. The Gateway SHALL create no token, and SHALL remove a service account that the request created.

#### Scenario: Instance requires an expiry
- **WHEN** Grafana requires an expiry that the request did not set, or caps it below the request's
- **THEN** the user SHALL see Grafana's message and no key SHALL exist

### Requirement: Creation and revocation are audited
Each creation and revocation SHALL be logged as a structured event with the actor's typed user UID, the namespace, the agent, the service account's name and ID and the token ID. Failed creation and revocation SHALL be logged with a closed failure class and without Grafana's message. No record SHALL contain a token or a Grafana credential.

#### Scenario: Audit record
- **WHEN** a key is created and later revoked
- **THEN** two events SHALL name the same actor, agent, account and token ID

### Requirement: Unsupported without credentials or role assignment
Without Grafana credentials for its access mode, or on a Grafana that has no role assignment API, key creation SHALL be unsupported: the create route SHALL answer `501` with the `unsupported` type and a reason, the list route SHALL answer `200` with no keys and creation unavailable for that reason, and nothing SHALL be created. The Gateway SHALL probe the role assignment API before it creates an account, and SHALL delete an account its own request created when a later step fails. The create route's reasons SHALL be `not_configured` and `no_role_assignment`, and the list route SHALL also report `namespace_not_served`.

#### Scenario: Grafana OSS
- **WHEN** Grafana answers that its role assignment API does not exist
- **THEN** creation SHALL be unsupported with `no_role_assignment` and no service account SHALL be created

#### Scenario: Failure after creating an account
- **WHEN** role assignment or the token creation fails for an account the request created
- **THEN** that account SHALL be deleted, and an account that existed before SHALL be kept

### Requirement: Grafana credentials by access mode
In `self-hosted` mode the Gateway SHALL call the Grafana API with the plugin's managed service account token and Grafana URL that the plugin host provides, with the `grafana_api_url` setting overriding the URL. In `cloud` mode it SHALL issue keys only when `grafana_api_url` is set and the host provides the access policy token and its exchange, and SHALL then call that URL with an access token exchanged for the route's stack namespace, for the `grafana` audience. Otherwise creation SHALL be unsupported. The Gateway SHALL NOT follow redirects, send a credential to another host, or log, return or store a credential. The setting SHALL be an absolute `http` or `https` URL without credentials, query or fragment, or startup SHALL fail with a secret-safe error.

#### Scenario: Cloud without the setting
- **WHEN** the access mode is `cloud` and `grafana_api_url` is not set, even though the host provides an access policy
- **THEN** creation SHALL be unsupported with `not_configured` and no token SHALL be exchanged

#### Scenario: Redirecting Grafana
- **WHEN** Grafana answers a request with a redirect
- **THEN** the Gateway SHALL NOT follow it, and the redirect target SHALL receive nothing

### Requirement: Delegation boundary declared by the plugin
The plugin's `plugin.json` SHALL declare the `iam` permissions its managed account needs, and nothing broader: create, read, write and delete service accounts, read the roles of users, add and remove roles on the delegate scope, the app access permission for this plugin, and exactly the five model invoker actions. It SHALL declare the Gateway-only role with only the app access permission for this plugin and no basic role grants. The role names, the role UIDs the Gateway assigns and the `iam` list SHALL agree with the manifest's model invoker role.

#### Scenario: Contract test
- **WHEN** `plugin.json`, the manifest and the role names are compared
- **THEN** the `iam` list SHALL equal the expected permissions, the invoker actions SHALL all be reads, and the app access role SHALL have no other permission

### Requirement: Offboarding and expiry are documented
A key SHALL outlive its owner's access, because Grafana does not link service accounts to users. The documentation SHALL state this, describe revocation, optional expiry and the administrator's step of deleting the user's `coding-agent-*-<user UID>` service accounts, and list the Grafana version, configuration and permissions each environment needs.

#### Scenario: Documentation
- **WHEN** the authentication guide is read
- **THEN** it SHALL explain the offboarding step, the limits, and the unsupported cases
