# Proposal

## Why

Applications using rotating credentials currently need to build their own transports or SDK middleware for OpenAI Responses, OpenAI-compatible Chat Completions, Bedrock Converse bearer authentication, and direct Anthropic. A long-lived model should be able to obtain the current credential on each attempt without rebuilding the rest of its configuration.

## What Changes

- Add optional typed credential callbacks for the four provider paths, with request context, per-attempt resolution, and credential-safe failure before provider I/O.
- Keep static authentication, Bedrock SigV4, Mantle, Vertex, and preconfigured OpenAI clients unchanged. Document the boundary of Grafana's existing token-exchange flow.

## Capabilities

### New Capabilities

- `provider-credential-resolution`: Resolve explicit provider credentials per request attempt without caching them in the model.

### Modified Capabilities

None.

## Impact

OpenAI, OpenAI-compatible, Bedrock and Anthropic provider modules and provider guides. No change to the provider contract, Gateway request format, or frontend wire format.
