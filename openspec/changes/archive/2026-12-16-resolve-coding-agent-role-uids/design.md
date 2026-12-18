## Decision

For a create that needs an assignment, use the official Grafana client's role list with `includeHidden=true`. Resolve every missing role by exact name before assigning any of them. Use the UID in the list response for each assignment, rather than deriving it. Reuse the list only within this operation.

A missing role or unusable UID is a Grafana dependency failure (`502 grafana_error`). Report the fixed `resolve_role_uids` step without logging upstream response data. On self-hosted Enterprise the managed issuer needs `roles:read` on `roles:*`; Cloud grants role-list access independently of the plugin manifest.

This is a Gateway IAM extension. The registered Vercel AI SDK baseline does not define Grafana role or service-account management.
