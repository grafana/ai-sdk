## Context

The Gateway deliberately maps issuer failures to a small set of public errors. Coding-agent key issuance is a Grafana-specific extension with no equivalent in the registered upstream `@ai-sdk/gateway@4.0.166`.

## Decision

Attach fixed step names and numeric upstream statuses to failures, preserving the existing error classification. Log once after the HTTP handler maps the error. Use typed status extraction for generated Grafana errors and capture the response code where a client would otherwise drop it. Keep credentials and upstream text out of the log, even on unexpected success statuses.
