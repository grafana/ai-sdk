## Context

Coding agents send a static bearer token. Grafana accepts a service account token on the Gateway's routes, and does not accept a Cloud access policy token without a token exchange that an agent cannot do. A developer who can invoke catalogs should get such a token without an administrator, and the token must reach nothing beyond invoking catalogs.

The Gateway runs as an App Platform plugin. The platform authenticates the caller, runs any access check a route declares, and delegates the caller's identity to the plugin. The plugin has no credential of its own for Grafana's service account and access-control APIs unless it declares `iam` permissions and the platform provisions them.

Facts about the platform that shape the design, read from Grafana's source for the 13.4 pre-release line and the pinned app SDK:

- A namespace route can declare an access check with the `x-grafana-declared-authz-*` extensions. Grafana runs it before the plugin, and with no parent object the check asks only whether the caller holds the stack role for the action. Service accounts and access policies pass it too, so the plugin must decide who is a user.
- Grafana's plugin API requires the plugin's app access permission of every caller except an access policy whose token grants the request. The Viewer basic role holds it by default, and so do Editor and Admin. A service account with no basic role and only the invoker role is therefore refused before it reaches any route.
- The service account API checks only `serviceaccounts:write` on the named account when creating a token. The scope of that permission in `iam` can only be `serviceaccounts:*`, so the plugin's account can create a token on any service account in its organization. Grafana adds no delegation check there.
- The role assignment API is Enterprise and Cloud only. It replaces an account's directly assigned roles, and its delegate scope limits the roles an assigner may hand out to those within the assigner's own permissions.
- Self-hosted Grafana provisions the managed service account, with the basic role None and in the default organization only, when the external service accounts feature and managed service accounts are on. Its token and Grafana's URL reach the plugin process as environment variables. Grafana Cloud runs one Gateway process for many stacks, so a single environment credential cannot be a stack's credential there. The plugin already holds an access policy token and a token exchange for its other calls.
- Token lifetime limits (`api_key_max_seconds_to_live`, `token_expiration_day_limit`) can require or cap an expiry, and Grafana words one refusal as plain text.

## Decisions

**Routes and the invoke check.** `POST`, `GET` and `DELETE` on `coding-agent-keys` and `coding-agent-keys/{id}` each declare `modelcatalogs` / `messages` / `get`, the check catalog inference uses. Anyone who can invoke catalogs can manage keys and nobody else, with no new role to administer. Reusing the check means the page's permission test and the route's agree.

**User-only decision.** A new decision, `DecideUser`, grants `key-management` access only to a verified identity actor of type user, whose token covers the route namespace, and whose direct caller is not an allowlisted internal service. It refuses service accounts, which includes every issued key, so a leaked key cannot mint more keys. It ignores the access mode. A user relayed by a service that is not on the allowlist is accepted: the Gateway cannot tell a platform hop from another service without an allowlist of its own, and Grafana's declared check has already run.

**Keys are not agent-specific.** A key is a bearer token that every coding agent sends the same way, and the Gateway does not bind a key to an agent and cannot authenticate which agent uses it. A considered alternative gave each user one service account per agent, from a closed set of agent IDs, to label keys and cap them per agent. The accounts would hold the same roles, so the split would isolate nothing: it is a label the Gateway cannot enforce. It would also make the set of agents a Gateway release concern, multiply the accounts and searches per user, and put a rule about agent IDs in the account name. One account per user, named from the verified UID alone, keeps the name derivation, the verification and the ownership check to a single account. Keys no longer say which agent they are for, so users tell them apart by creation time and last use and create one for each machine or agent they want to revoke separately. Usage and audit attribute to the user, which is the identity the security review needs; an agent-level breakdown would have to come from the client side and is not a Gateway concern. Pages that generate agent setup files take the agent from their own selection, not from the key.

**Two roles.** The issue proposed only the model invoker role. Because of the app access requirement above, the account holds a second role, declared by the plugin, that grants `plugins.app:access` on this plugin and nothing else, with no basic role grants. Rejected alternatives: the Viewer basic role adds dashboards and data source access; the built-in app access reader role grants app access to every app plugin. App access opens the whole plugin API, so a key can also reach the namespace routes, the settings reads and the sign-in-only endpoints that any caller with app access reaches. An Editor already reaches the same, so the widening matters only where an administrator removed app access from Editor to restrict the Gateway. The documentation says so.

**The Gateway is the delegation boundary.** The plugin's `iam` permissions are exactly: create, read and write service accounts; read user roles; add and remove roles on the delegate scope; app access for this plugin; and the five model invoker actions. The delegate scope then caps what the plugin can assign. Because Grafana does not limit token creation to accounts the plugin made, the Gateway enforces the rest:

- The account name is `coding-agent-<user UID>`, from the verified UID alone, which is restricted to letters, digits, hyphens and underscores.
- The Gateway takes no account ID from a caller. It finds the account by exact derived name, because Grafana's search is a substring match, and revokes a token only when it is among that account's tokens.
- On the account it found or created, it checks the exact name, the basic role None, enabled and not app-managed before it changes the roles or creates a token, so a refused account is left as it is. It then reads the roles once and, when they are not exactly the two, replaces them with one assignment, which Grafana applies as the whole set.
- The managed account serves only its own organization's namespace, and the exchanged token serves only stack namespaces. For any other namespace no credential is sent with the request; the only call is the one-time lookup of the managed account's own organization.

**Credentials by access mode.** `self-hosted` mode uses the managed service account token and Grafana's URL, with `grafana_api_url` overriding the URL. `cloud` mode issues keys only when `grafana_api_url` is set and the host provides the access policy token and its exchange; it then exchanges a token per stack namespace for the `grafana` audience and sends it as an access token. Both go through one narrow client interface, so the service does not know which it has. A client never follows redirects or sends a credential to another host.

**Unsupported, not partial.** The Gateway probes the role assignment API before it creates anything. Where it is absent, as on Grafana OSS, and where the Gateway has no credentials, creation answers `501 unsupported` with a reason and the list route reports creation unavailable. An account that a request created stays when a later step fails: the user's concurrent requests share it, and a request that deleted it would delete the tokens the others created, so the next creation checks and completes it. Recommended over the alternative of an Editor basic role with consent: that is far broader than invoking models, and the managed account, which has the basic role None, cannot create an account with a higher role anyway.

**Limits, expiry and audit.** Ten live keys per user and an optional expiry of 1 to 365 days, both constants, not settings. Ten keys lets a developer hold one key for each of a few machines and agents they want to tell apart, and rotate one by creating its replacement before revoking it, while keeping the tokens on the account few enough to review in a list. It stays small because every live key is a credential that outlives its owner's access. Grafana's expiry-limit refusals are surfaced with Grafana's message. Each creation and revocation is a structured log event with the actor, namespace, account and token ID, never the token.

**Concurrent requests without a lock.** One user's requests can run together, for example a double click on the first creation. A lock would cover one process, not several replicas, so the design does not depend on one. When Grafana refuses to create the account because an account of that name now exists, the Gateway looks it up again and applies the same checks to it as to any account it finds. The cap on live keys is checked before the token is created, so keys created at the same moment can exceed it briefly, which is acceptable: the cap bounds what a user holds over time, not an instant. The Gateway does not limit how often a user creates keys. A per-process counter would not hold across replicas, and the cap already bounds the tokens a user holds. A concurrency test found that deleting an account the request created, when a later step failed, also deleted the tokens that concurrent requests had created on it, which is why no request deletes the account.

**Offboarding.** A service account has no owner link, so a key outlives its owner's access. Revocation, optional expiry and an administrator deleting the user's `coding-agent-<user UID>` account are the controls, and the documentation says so. A per-request owner check is rejected: it puts Grafana on the hot path of every inference call and needs wider `iam` permissions. A cleanup sweep is a follow-up.

## Upstream comparison

The Vercel AI SDK has no counterpart for issuing credentials to a Grafana user. This surface touches no stream part, UI chunk, provider message, request conversion, tool orchestration or other parity surface, so it adds no conformance fixture, no `PARITY.md` row and no `upstream.yaml` entry. The `gateway-caller-access` and routes behavior it extends is Gateway host behavior with no upstream contract either.

## Deviations

The issue's "only the model invoker role" becomes the invoker role plus the Gateway-only app access role. The reason and the alternatives are above.

## Risks / Trade-offs

- The plugin's account can mint tokens on any account in its organization, so a defect in the name derivation, the verification or the ownership checks is a privilege escalation. These are the Gateway's hard requirements and each has a test against a fake Grafana.
- An administrator who changes an account between the Gateway's check and token creation is not guarded against. Grafana evaluates a token's privileges when it is used, so a re-check at creation would not protect keys that already exist.
- The key cap is checked before a key is created, so keys created at the same moment can exceed it briefly. The Gateway does not limit how often a user creates keys, and the documentation says so.
- A failed creation can leave the account it created, with the basic role None, without a token, and with the roles that Grafana left it; the next creation checks and completes it, and an administrator can delete it.
- There is no self-hosted switch to turn issuance off other than not enabling managed service accounts.
- The tests run against a fake Grafana and the platform host in process. They do not prove role assignment, the delegation cap or the app access role on a real Grafana, and they do not prove that an issued key works for catalog inference or is refused elsewhere.

## Open items

Checks after landing, on a dev Cloud stack and a self-hosted Enterprise instance:

1. `grafana_api_url` routes to each stack's Grafana.
2. The exchanged token authenticates on the legacy API for service accounts, tokens and role assignment.
3. The delegate cap accepts the access policy's permissions. Cloud access policies list actions without scopes, and if Grafana expands an unscoped action to every scope when it builds the exchanged token, `users.roles:add` and `users.roles:remove` could exceed the delegate scope, and the cap would not apply. Granting a fixed role in the access policy, whose permissions keep their real scopes, is an option to evaluate. Cloud issuance stays off until this is settled.
4. The role UIDs there equal the computed `fixed_` and `plugins_` UIDs, and the role list returns the names the Gateway compares.
5. A created key works for catalog inference and is refused on other APIs and on catalog writes.
6. A wrong `grafana_api_url` that answers `404` reports `no_role_assignment`.

Decisions recorded for the security review: the reach of app access above, no kill switch, the acceptance of a relayed user, the per-process limits and the check-to-create window.
