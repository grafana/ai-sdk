## Context

The pinned Vercel Gateway client (`@ai-sdk/gateway` 4.0.163) consumes credentials; it has no corresponding Grafana credential-issuance API. This control-plane API does not change inference, provider protocols or conformance fixtures.

## Route and ownership

Use GET, POST and DELETE on the same namespaced route. Grafana checks catalog invoke access via the declared `modelcatalogs/messages:get` permission before invoking the Gateway. The Gateway accepts only a verified user identity in the authorized namespace, including a user represented by a verified delegated identity. Use the user's UID to derive `coding-agent-<user UID>`; no request data selects an account or token. Grafana's browser CSRF middleware covers these routes.

Check the exact service account name, basic role None and the assigned roles before using the account. Add only missing roles on create. Refuse unexpected roles rather than repair them. This check cannot be atomic with an administrator editing the account in Grafana. Catalog-grants and app access are evaluated by Grafana when the credential is used.

## Rotation

Delete old tokens before minting a new one; a leaked key stops working even if minting later fails. A failed mint may leave no key. Concurrent creates can briefly leave multiple tokens; view shows the newest usable token, revoke removes them all, and the next successful create converges. Never delete the account. A key is not automatically revoked when the user loses access: an administrator can revoke the service account's tokens during offboarding.

## Issuer

Self-hosted uses the managed service account via `GF_APP_URL` and `GF_PLUGIN_APP_CLIENT_SECRET`. Read its org from Grafana to enforce the default-org boundary, including instances whose default is not org 1. OSS cannot assign fixed roles.

Cloud requires `grafana_com_api_url` and `grafana_com_api_token` (`GF_PLUGIN_GRAFANA_COM_API_URL` and `GF_PLUGIN_GRAFANA_COM_API_TOKEN`) plus the existing `GF_API_ACCESS_TOKEN_EXCHANGE_URL` and `GF_API_ACCESS_CAP_TOKEN`. The configured Grafana.com API base includes `/api`; its bearer reads the instance URL for the verified `stacks-<id>` namespace. Cache successful lookups. Exchange for that namespace with audience `grafana` and send the short-lived credential in `X-Access-Token` to the stack's legacy API. Live Cloud and Enterprise verification is separate from source and mounted OSS checks.

Issuer HTTP clients follow same-origin redirects only. Refusing an origin change prevents the Cloud access-token header from reaching a different origin.

The Grafana issuer needs `serviceaccounts:create`, `serviceaccounts:read` and `serviceaccounts:write` on `serviceaccounts:*`, `users.roles:read` on `users:*`, and `users.roles:add` on `permissions:type:delegate`. Delegation also requires all permissions held by the two assigned roles: the catalog invoker's actions and `plugins.app:access` on `plugins:id:grafana-aigateway-app`. Declare the self-hosted permissions in the plugin; Cloud deployment grants equivalent permissions independently of how they are represented. The issuer's token-write ability is not restricted by Grafana to the derived account name, so the Gateway's account selection is a security boundary.
