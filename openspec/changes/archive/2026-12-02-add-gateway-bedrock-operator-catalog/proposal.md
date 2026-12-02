# Proposal

## Why

An operator cannot point an existing Gateway alias at an Amazon Bedrock model or inference profile, even though the SDK already implements Converse. Applications should be able to keep using the same alias and access policy while the operator changes its primary or fallback.

## What Changes

- Add named `type: bedrock` instances to the startup-loaded operator catalog. Require an explicit AWS region and use the deployment's AWS workload chain with SigV4. Never let a Bedrock bearer token or endpoint environment default override that choice. Validate local configuration before readiness without fetching credentials or calling AWS.
- Resolve listed model IDs and inference profiles through existing authenticated discovery and routing. Preserve actual attempt attribution, cancellation and no replay after commitment.
- Reuse the Go Converse adapter over the bounded Gateway transport. Only a successful native `ConverseStream` response with the AWS event-stream media type may bypass the total body limit; its frames and lifecycle remain bounded.
- Serve supported requests over ProviderWire V4, Chat Completions and Anthropic Messages. Protect ownership of the mapped prompt and tools while preserving safe native options and represented results. Add offline plugin-host and SDK evidence, including signed reasoning replay and pre-I/O refusal of an unsupported custom tool-result part.
- Do not enable Bedrock BYOK, saved stack catalogs, inventory, health, operator-wide unlisted models, Mantle or other Bedrock inference APIs.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-provider-configuration`: operator-only Bedrock instances, account isolation, discovery and invocation evidence.
- `bedrock-provider`: explicit SigV4-only selection without changing the direct SDK default.
- `gateway-resource-policy`: operation-aware bounds for native Bedrock HTTP responses and binary stream frames.
- `gateway-native-provider-options`: ownership protections for consumed Converse options and headers.
- `gateway-openai-chat-completions-adapter`: candidate-local translation for the supported Converse subset.
- `gateway-anthropic-messages-adapter`: candidate-local translation for the supported Converse subset.

## Impact

The Gateway adds the existing Bedrock provider module as a dependency. The changes are in operator configuration and candidate construction, native HTTP and option policies, the two compatibility translators and tests. ProviderWire uses its existing V4 mapping; public routes, wire schemas and account authorization rules are unchanged. The operator guide and Gateway resource and compatibility docs describe the support boundary.
