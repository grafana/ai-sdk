## Context

The Gateway deliberately maps issuer failures to a small set of public errors. Coding-agent key issuance is a Grafana-specific extension with no equivalent in the registered upstream `@ai-sdk/gateway@4.0.166`.

## Decision

Attach fixed step names and numeric upstream statuses to failures, preserving the existing error classification. Log once after the HTTP handler maps the error. Use typed status extraction for generated Grafana errors and the direct response code for non-200 Grafana.com lookup responses. Where no typed status is exposed, including token exchange errors, log the step alone. Leave HTTP transport and token exchange caching and retries unchanged. Keep credentials and upstream text out of the log, even on unexpected success statuses.
