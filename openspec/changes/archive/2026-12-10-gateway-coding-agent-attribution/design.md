## Context

The catalog parent and authorization middleware run before private ingress hint capture. Customer remote write already observes the logical model call outside fallback. The approved Gateway-mode usage design separates this layer from client-side capture and page setup.

## Decisions

- Retain the existing request correlation for generic records. For a verified typed user or service account and a valid native session hint, use a versioned SHA-256 domain and length-prefixed tuple (typed principal, catalog name, base agent, native ID). The destination already isolates stacks; request class does not split the conversation.
- The authenticated innermost identity supplies a typed numeric subject and a separate UID. Keep the verified service-account reference private to customer generation export. Use the existing stack-bound Cloud issuer and org-scoped account GET. Bound and cache the lookup. Reserve the full OTLP send budget separately, and skip the lookup when the delivery authority or caller deadline leaves no enrichment time. Do not wait for enrichment in inference.
- Revise both allowlists together to `metadata-only-v3`. Only token histograms gain the closed base-agent dimension and the inclusive marker. Store the owner as generation metadata, not as a tag or metric label.
- This is a Gateway extension, not an upstream AI SDK protocol change. Local tests verify signed forwarded-claim handling and exported signals; the Cloud router claims, deployed reader permissions, stock-client headers and Sigil storage/query behavior require live verification.

## Non-goals

Client capture coordination or opt-out, setup page updates, authentication changes, richer payload capture, or changes to inference.
