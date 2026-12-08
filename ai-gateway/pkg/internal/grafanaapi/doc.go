// Package grafanaapi is the Gateway's client for the Grafana HTTP API it calls
// as itself: the service account, service account token and role assignment
// endpoints that coding-agent key issuance needs.
//
// A [Client] calls Grafana through the generated Grafana OpenAPI client and
// adds what that client leaves to its user. Its transport authenticates each
// request with a [Credentials] for the route namespace, never follows a
// redirect, and bounds the response. The Client maps the generated client's
// typed refusals to this package's sentinel errors. An answer that is not a
// Grafana JSON document, as a proxy's page is not, has no status the Client
// can read, and is an error that is none of the sentinels.
//
// [ManagedAccount] sends the plugin's managed service account token, which
// Grafana gives a plugin that declares `iam` permissions. [TokenExchange] sends
// an access token that the plugin's access policy exchanges for the
// namespace's stack. Both refuse namespaces they do not serve, and neither is
// ever logged or returned.
package grafanaapi
