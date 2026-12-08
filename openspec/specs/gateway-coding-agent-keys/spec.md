# gateway-coding-agent-keys Specification

## Purpose
Let a signed-in user who can already call stored catalogs create, list and revoke their own coding-agent keys: Grafana service account tokens that carry only the model invoker permissions and app access to the Gateway plugin. The Gateway issues them through the plugin's own managed credentials, keeps its delegation boundary narrow, and never stores or logs a token.

## Requirements

### Requirement: Key routes under the Gateway API
The Gateway SHALL serve three namespace routes. `POST {prefix}/coding-agent-keys` SHALL create a key from an optional JSON body with an optional `expiresInDays`. `GET {prefix}/coding-agent-keys` SHALL list the caller's keys. `DELETE {prefix}/coding-agent-keys/{id}` SHALL revoke one. The committed manifest SHALL declare, on every operation, the access check that catalog inference uses: the `get` verb on the `messages` subresource of `modelcatalogs`, with no parent object, so that Grafana refuses a caller without the model invoker permission before the Gateway runs.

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

### Requirement: One account for each user
A key SHALL be a token of the user's service account, which the Gateway names `coding-agent-<user UID>`. A key SHALL NOT be tied to an agent: one key works for every coding agent, and no request, response, listing or audit record SHALL name an agent. The user UID SHALL be the verified identity actor's UID and SHALL contain only letters, digits, hyphens and underscores, up to 40 of them. Nothing else in a request SHALL contribute to the name.

#### Scenario: Names are exact
- **WHEN** two different user UIDs are named
- **THEN** their account names SHALL differ

#### Scenario: Not tied to an agent
- **WHEN** a user creates two keys and uses them with different coding agents
- **THEN** both SHALL be tokens of the same service account, and the create response, the listing and the audit record SHALL name no agent

### Requirement: Account shape and checks before each token
The Gateway SHALL create the service account with the basic role `None`, and SHALL give it exactly two directly assigned roles: the model invoker role and a Gateway-only role that holds only the app access permission for the Gateway plugin. It SHALL check the account it found or created for exactly the derived name, the basic role `None`, no disabled state and no app-managed state before it changes the account's roles or creates a token, and SHALL refuse an account that fails, so that a refused account is left exactly as it is. It SHALL then read the account's directly assigned roles. An account that holds any role other than those two SHALL be refused and left as it is. The Gateway SHALL add each of the two roles that the account lacks, one at a time, and SHALL NOT remove a role. A key SHALL therefore hold no basic role and no permission beyond the model invoker permissions and app access to the Gateway plugin. App access opens the whole plugin API, so a key can also reach the plugin's namespace routes and the settings reads that any caller with app access reaches.

#### Scenario: New account
- **WHEN** a user creates their first key
- **THEN** the account SHALL have the basic role `None` and exactly the two roles, and the token SHALL work for catalog inference

#### Scenario: Account changed by an administrator
- **WHEN** the account has a basic role other than `None`, is disabled, or is managed for an app
- **THEN** no token SHALL be created, the account and its roles SHALL be left as they are, no role assignment SHALL be attempted, and the user SHALL get a `409` `account_unusable` document

#### Scenario: Name conflict
- **WHEN** Grafana refuses to create the account because another account has the same login, and a lookup by the derived name finds none
- **THEN** the user SHALL get the same `409` `account_unusable` document and nothing SHALL be created

#### Scenario: Concurrent creation
- **WHEN** Grafana refuses to create the account because a concurrent request of the same user just created it
- **THEN** the Gateway SHALL look the account up again and apply the same checks to it before it changes its roles or creates a token

#### Scenario: Extra role
- **WHEN** the account holds a role other than the two, whether or not it holds them
- **THEN** no token SHALL be created, no role SHALL be added or removed, and the user SHALL get a `409` `account_unusable` document

#### Scenario: Missing role
- **WHEN** the account lacks one or both of the two roles and holds no other role
- **THEN** the Gateway SHALL add the missing roles before it creates a token, and SHALL refuse the request if it cannot

#### Scenario: A role added at the same moment
- **WHEN** Grafana refuses the addition of a role because a concurrent request of the same user just added it
- **THEN** the Gateway SHALL read the roles again, and SHALL continue when the account holds the role

#### Scenario: Catalog writes and other permissions
- **WHEN** a key is used for a catalog write or for an API that needs a permission outside the invoker permissions and app access
- **THEN** Grafana SHALL refuse it

### Requirement: Tokens are returned once and never stored
The create request SHALL have the media type `application/json`, or the Gateway SHALL answer `415` before any Grafana call. The create response SHALL carry the token once. The Gateway SHALL NOT store it, log it, put it in an audit record, a metric or an error, and SHALL NOT return it from the list route. Responses of the key routes SHALL be marked `Cache-Control: no-store`.

#### Scenario: Token handling
- **WHEN** a key is created, listed and revoked
- **THEN** the token SHALL appear only in the create response, and no log, metric or later response SHALL contain it

### Requirement: Users manage only their own keys
List and revoke SHALL consider only the service account whose name is derived from the caller's own UID, found by exact name. The Gateway SHALL NOT accept a service account ID from a caller and SHALL revoke a token ID only when it is among the tokens of that account, so that another user's key, an unrelated account's token and an unknown ID are all answered as not found, with nothing deleted. A user whose UID is a prefix or suffix of another's SHALL NOT see the other's keys.

#### Scenario: Another user's key
- **WHEN** a user revokes the ID of a key that belongs to another user
- **THEN** the answer SHALL be `404` `not_found` and the key SHALL still work

#### Scenario: Revoked key
- **WHEN** a user revokes their own key
- **THEN** Grafana SHALL refuse the token afterwards, and the key SHALL no longer be listed

#### Scenario: Listing
- **WHEN** a user lists their keys
- **THEN** each SHALL show its ID, creation time, last use where Grafana reports it, and expiry, newest first, without its token

### Requirement: One organization
The Gateway SHALL issue keys only in the organization of the Grafana credentials it holds. With the plugin's managed service account, the route namespace SHALL resolve to that account's organization; with an access policy, it SHALL be a stack namespace the token exchange serves. For any other namespace the Gateway SHALL send no credential with the request and make no change, apart from the one-time lookup of the managed account's own organization, and SHALL answer create and revoke with `403` `forbidden` and list with creation unavailable for that reason.

#### Scenario: Other organization
- **WHEN** a user in another organization's namespace calls a key route
- **THEN** no service account SHALL be created or read, and no credential SHALL be sent for it

### Requirement: Named limits
The Gateway SHALL cap live keys at ten per user, counting tokens that have neither expired nor been revoked, and SHALL answer the next creation with `409` `key_limit`. The Gateway SHALL check the cap before it creates a key, so keys created at the same moment can exceed it briefly, and the documentation SHALL say so. It SHALL NOT limit how often a user creates keys. A key SHALL not expire unless the user chooses an expiry of 1 to 365 whole days.

#### Scenario: Key cap
- **WHEN** a user holds ten live keys and creates another
- **THEN** the creation SHALL be refused and no token SHALL be created

#### Scenario: Expired keys do not count
- **WHEN** some of the user's tokens have expired or been revoked
- **THEN** they SHALL NOT count toward the cap

#### Scenario: Creations at the same moment
- **WHEN** one user creates several keys at the same moment
- **THEN** each request SHALL get its key or the cap refusal, all keys SHALL be tokens of the one service account, and the keys created together MAY exceed the cap

#### Scenario: Expiry outside the range
- **WHEN** `expiresInDays` is below 1, above 365 or not a whole number
- **THEN** the request SHALL be refused as invalid before any Grafana call

### Requirement: Grafana's expiry limits are surfaced
When Grafana refuses a token with a `400` whose message names the token's expiration, because of its instance limits on token lifetime, the Gateway SHALL answer `400` `expiry_refused` with Grafana's own message, bounded and with no markup or control characters. A refusal that Grafana does not word as a JSON document, as an error page of a proxy in front of Grafana or the one expiry refusal that Grafana words as plain text, SHALL be reported as a failure of Grafana, `502` `grafana_unavailable`, not as an expiry refusal. Any other Grafana refusal of a token SHALL NOT be reported as an expiry refusal. The Gateway SHALL create no token.

#### Scenario: Instance requires an expiry
- **WHEN** Grafana requires an expiry that the request did not set, or caps it below the request's, and words the refusal as a JSON document
- **THEN** the user SHALL see Grafana's message and no key SHALL exist

#### Scenario: Refusal that is not a JSON document
- **WHEN** Grafana, or a proxy in front of it, refuses a request with a body that is not a JSON document
- **THEN** the user SHALL get a `502` `grafana_unavailable` document without Grafana's text, and no key SHALL exist

### Requirement: Creation and revocation are audited
Each creation and revocation SHALL be logged as a structured event with the actor's typed user UID, the namespace, the service account's name and ID and the token ID. Failed creation and revocation SHALL be logged with a closed failure class and without Grafana's message. No record SHALL contain a token or a Grafana credential.

#### Scenario: Audit record
- **WHEN** a key is created and later revoked
- **THEN** two events SHALL name the same actor, account and token ID

### Requirement: Unsupported without credentials or role assignment
Without Grafana credentials for its access mode, or on a Grafana that has no role assignment API, key creation SHALL be unsupported: the create route SHALL answer `501` with the `unsupported` type and a reason, the list route SHALL answer `200` with no keys and creation unavailable for that reason, and nothing SHALL be created. The Gateway SHALL probe the role assignment API before it creates an account. An account that a request created SHALL stay when a later step fails, because concurrent requests of the user share it and no request deletes it; the next creation SHALL check and complete it. The create route's reasons SHALL be `not_configured` and `no_role_assignment`, and the list route SHALL also report `namespace_not_served`.

#### Scenario: Grafana OSS
- **WHEN** Grafana answers that its role assignment API does not exist
- **THEN** creation SHALL be unsupported with `no_role_assignment` and no service account SHALL be created

#### Scenario: Failure after creating an account
- **WHEN** role assignment or the token creation fails for an account the request created
- **THEN** the account SHALL stay with no token from that request, and the next creation SHALL apply the same checks to it and complete it

### Requirement: Grafana credentials by access mode
In `self-hosted` mode the Gateway SHALL call the Grafana API with the plugin's managed service account token and Grafana URL that the plugin host provides, with the `grafana_api_url` setting overriding the URL. In `cloud` mode it SHALL issue keys only when `grafana_api_url` is set and the host provides the access policy token and its exchange, and SHALL then call that URL with an access token exchanged for the route's stack namespace, for the `grafana` audience. Otherwise creation SHALL be unsupported. The Gateway SHALL NOT follow redirects, send a credential to another host, or log, return or store a credential. The setting SHALL be an absolute `http` or `https` URL without credentials, query or fragment, or startup SHALL fail with a secret-safe error.

#### Scenario: Cloud without the setting
- **WHEN** the access mode is `cloud` and `grafana_api_url` is not set, even though the host provides an access policy
- **THEN** creation SHALL be unsupported with `not_configured` and no token SHALL be exchanged

#### Scenario: Redirecting Grafana
- **WHEN** Grafana answers a request with a redirect
- **THEN** the Gateway SHALL NOT follow it, and the redirect target SHALL receive nothing

### Requirement: Delegation boundary declared by the plugin
The plugin's `plugin.json` SHALL declare the `iam` permissions its managed account needs, and nothing broader: create, read and write service accounts, read the roles of users, add roles on the delegate scope, the app access permission for this plugin, and exactly the five model invoker actions. It SHALL declare the Gateway-only role with only the app access permission for this plugin and no basic role grants. The role names, the role UIDs the Gateway assigns and the `iam` list SHALL agree with the manifest's model invoker role.

#### Scenario: Contract test
- **WHEN** `plugin.json`, the manifest and the role names are compared
- **THEN** the `iam` list SHALL equal the expected permissions, the invoker actions SHALL all be reads, and the app access role SHALL have no other permission

### Requirement: Offboarding and expiry are documented
A key SHALL outlive its owner's access, because Grafana does not link service accounts to users. The documentation SHALL state this, describe revocation, optional expiry and the administrator's step of deleting the user's `coding-agent-<user UID>` service account, and list the Grafana version, configuration and permissions each environment needs.

#### Scenario: Documentation
- **WHEN** the authentication guide is read
- **THEN** it SHALL explain the offboarding step, the limits, and the unsupported cases
