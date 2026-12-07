// Package grafanaapi is the Gateway's narrow client for the Grafana HTTP API
// it calls as itself: the service account, service account token and role
// assignment endpoints that coding-agent key issuance needs.
//
// A [Client] authenticates each request with a [Credentials] for the route
// namespace. [ManagedAccount] sends the plugin's managed service account
// token, which Grafana gives a plugin that declares `iam` permissions.
// [TokenExchange] sends an access token that the plugin's access policy
// exchanges for the namespace's stack. Both refuse namespaces they do not
// serve, and neither is ever logged or returned.
package grafanaapi
