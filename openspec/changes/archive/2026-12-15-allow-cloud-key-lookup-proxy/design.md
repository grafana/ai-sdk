## Decisions

- The deployment-configured Grafana.com lookup root may use HTTP for an in-cluster proxy. Only the lookup credential goes to that origin. The URL returned by the lookup still requires HTTPS before the Gateway exchanges or sends a stack credential.
- Keep the existing URL restrictions and same-origin redirect policy. The Gateway reports fixed reason categories rather than configuration values or underlying errors, and still serves when the issuer is unavailable.

## Upstream

The pinned Vercel AI SDK Gateway implements model routing, not Grafana stack discovery or service-account key issuance. There is no corresponding upstream contract.
