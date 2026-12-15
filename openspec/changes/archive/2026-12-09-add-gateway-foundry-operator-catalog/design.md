## Decisions

- Use `type: azure-foundry`, `baseURL`, and `apiKeyEnv` on named operator instances. `baseURL` is consistent with existing operator endpoint fields; the Foundry SDK normalizes the HTTPS resource host or `/anthropic` root. Validate settings and all targets locally before key lookup. Validate the resolved key without calling Azure. Readiness does not establish key validity or deployment availability in Foundry.
- Put `deployment` on each target, not the provider instance. Use a bounded bare deployment name and a bare `claude-*` model ID; do not require a static model allowlist. Deduplicate Foundry destinations by instance and deployment, not the canonical Claude ID, so different deployments of one model remain independently selectable without retrying the same deployment under another label. Do not publish deployment or account settings in discovery.
- Use `azure` in `gateway.order` and `gateway.only`. The registered `@ai-sdk/gateway@4.0.163` uses provider slugs (for example, `anthropic` and `bedrock`), not account names or API kinds. There is no Foundry constructor in registered `@ai-sdk/anthropic@4.0.115`; this is a Go Gateway extension of the existing Foundry provider, not an upstream provider port.
- Use the shared Anthropic adapter and Gateway's bounded client with zero SDK retries. Keep the canonical model ID for adapter capabilities and response identity and send only the deployment name in the native model field. Reuse the standard configured fallback and commitment path. Use the Anthropic call option namespace and refuse container skills and server-side fallback rather than forwarding unverified capabilities.
- Keep Foundry construction on the operator path. Request BYOK and saved-catalog provider types and credential resolution remain unchanged.

## Verification

Use deterministic native responses through the plugin test host, including the three inbound routes in unary and streaming modes. Test local configuration rejection, account isolation, discovery, and ordered fallback. This is synthetic Gateway evidence, not live Foundry conformance.
