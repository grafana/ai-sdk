## Why

A developer who can already call a stack's model catalogs has no way to connect a coding agent without an administrator. A coding agent needs a static bearer token, and Grafana accepts service account tokens on the Gateway's routes. Creating one by hand takes an administrator for any role beyond the creator's own, and nothing limits the token to catalogs.

## What Changes

- Add three namespace routes to the Gateway API: create, list and revoke a user's own coding-agent keys. A key is a Grafana service account token on the user's own service account, which has the basic role None and exactly two roles: the model invoker role and a Gateway-only role that holds the app access permission for the plugin. A key is not tied to an agent: one key works for every coding agent.
- Decide the routes for verified users only, after Grafana runs the same declared access check that catalog inference uses.
- Issue the keys through the plugin's own Grafana credentials. Self-hosted Grafana gives the plugin a managed service account. In Grafana Cloud the Gateway exchanges its access policy token for each stack, and does so only when the operator configures it.
- Declare the delegation boundary in `plugin.json`: the plugin's `iam` permissions and the Gateway-only role.
- Answer a typed `unsupported` and create nothing where Grafana cannot assign roles to service accounts, as in Grafana OSS, or where the Gateway has no credentials for it.
- Verify the account before every token, and scope list and revoke to the caller's own accounts. Return the token once, never store or log it, audit each creation and revocation, and apply a cap on live keys and an optional expiry.
- Document the routes, the offboarding step and the setup per environment.

## Non-goals

- The page that uses the routes, and the agent setup files it generates.
- A cleanup sweep for keys whose owners lost access, and a per-request check of the owner. Revocation, optional expiry and an administrator's runbook cover offboarding for now.
- A limit on how often a user creates keys. The cap on live keys bounds what a user holds, and a counter in one process would not hold across replicas.
- Keys limited to one catalog. No catalog-level permission exists.
- Keys tied to one coding agent, and a per-agent breakdown of usage. A key works for every agent.
- Role assignment on Grafana OSS. It offers manual setup with an existing token.
- Proving the Grafana Cloud path. It ships off unless configured, and its live check follows landing.

## Capabilities

### New Capabilities

- `gateway-coding-agent-keys` defines the key routes, the account each key belongs to, ownership, limits, audit, the credentials by access mode, the unsupported answers and the plugin's delegation boundary.

### Modified Capabilities

- `gateway-caller-access` gains the key-management access class and states that the key routes are the exception to the no-Gateway-specific-role rule for namespace routes.

## Impact

Gateway routing, access decisions, the manifest, `plugin.json`, a new Grafana client and the plugin's settings change. The authentication guide, the Gateway README, the architecture walkthrough and the glossary change. Inference, discovery, catalog routes and their access decisions keep their behavior.
