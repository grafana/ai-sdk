# Design

## Transport and attribution

Use the App SDK token-exchange transport and Authlib signer with exact audience and namespace from Gateway admission. Reuse the host's App Platform router and its TLS trust, with a separate service signer and redirect refusal for both clients. The request has a finite timeout and fixed path. Keep token response bodies and caller authentication out of discovery diagnostics. An explicitly configured internal HTTP signer requires the host's trusted network path.

## Mapping and publication

Read the singleton once. Match both returned enabled-stack IDs against the namespace's Cloud stack ID. Host-selected origins specify the supported direct generations API and Cloud OTLP gateway by signal. The former uses the AgentO11y tenant ID and the latter uses the Grafana instance ID. The host supplies each signal's write reference and version. Missing references omit that signal. The resolver applies the existing policy defaults to its own configured signals.

Feed one observation into the current cache's lookup, freshness and retry ownership. A paired attempt updates both validated components before publishing once under the cache lock. The existing controller orders per-signal delivery authority and prevents late completions from publishing. Opaque revisions track content changes and have no ordering semantics. Workload reachability, upstream freshness and deployed write authority require direct verification.

## Upstream alignment

The registered Vercel baseline is `ai` 7.0.184 and `@ai-sdk/gateway` 4.0.157 at commit `71aa4dd03a840c9a98bc7426402a96fb9fe147c2`. App Platform settings and customer delivery authority belong to the Grafana host. The change keeps provider, orchestration, and frontend protocol behavior outside this integration.
