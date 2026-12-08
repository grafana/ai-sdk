// Package codingagentkeys issues, lists and revokes coding-agent keys: Grafana
// service account tokens that let one user's coding agent call catalogs.
//
// A key is a token of the user's service account, named
// coding-agent-<user UID>. A key is not tied to an agent: it works for every
// coding agent, so a user has one account. The account has the basic role None
// and exactly two roles: the model invoker role, and a Gateway-only role that
// holds the app access permission the plugin API needs. The Gateway derives the
// account name from the verified user, checks the account before it changes its
// roles or creates a token, and never takes an account or token ID from a caller without
// finding it under that user's own account. The token is returned once and
// never stored or logged; creation and revocation are audited.
//
// The Gateway reaches Grafana through the [Grafana] interface, whose
// implementation is [github.com/grafana/ai-sdk/ai-gateway/pkg/internal/grafanaapi.Client].
// Without Grafana credentials, or on Grafana without a role assignment API,
// creation is unsupported and creates nothing.
//
// This surface has no upstream Vercel AI SDK counterpart.
package codingagentkeys
