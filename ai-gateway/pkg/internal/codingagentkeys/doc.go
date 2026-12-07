// Package codingagentkeys issues, lists and revokes coding-agent keys: Grafana
// service account tokens that let one user's coding agent call catalogs.
//
// A key belongs to a closed set of service accounts named
// coding-agent-<agent>-<user UID>. Each has the basic role None and exactly two
// roles: the model invoker role, and a Gateway-only role that holds the app
// access permission the plugin API needs. The Gateway derives the account name
// from the verified user and a known agent, verifies the account before every
// token it creates, and never takes an account or token ID from a caller
// without finding it under that user's own accounts. The token is returned once
// and never stored or logged; creation and revocation are audited.
//
// The Gateway reaches Grafana through the [Grafana] interface, whose
// implementation is [github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi.Client].
// Without Grafana credentials, or on Grafana without a role assignment API,
// creation is unsupported and creates nothing.
//
// This surface has no upstream Vercel AI SDK counterpart.
package codingagentkeys
