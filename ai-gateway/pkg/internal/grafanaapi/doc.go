// Package grafanaapi is the Gateway's client for the Grafana HTTP API it calls
// as itself: the service account, service account token and role assignment
// endpoints that coding-agent key issuance needs.
//
// A [Client] calls Grafana through the generated Grafana OpenAPI client and
// adds what that client leaves to its user. Its transport authenticates each
// request with a [Credentials] for the route namespace, never follows a
// redirect, bounds the response, and turns every refusal, whether Grafana or a
// proxy in front of it worded it as JSON or as short plain text, into a
// document the generated client decodes, so that a status keeps its meaning.
// The Client maps refusals to this package's sentinel errors.
//
// [ManagedAccount] sends the plugin's managed service account token, which
// Grafana gives a plugin that declares `iam` permissions. [TokenExchange] sends
// an access token that the plugin's access policy exchanges for the
// namespace's stack. Both refuse namespaces they do not serve, and neither is
// ever logged or returned.
package grafanaapi
