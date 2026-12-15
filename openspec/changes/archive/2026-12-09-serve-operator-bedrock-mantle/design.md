## Context

The operator catalog already supports regional Bedrock Converse using a lazy workload credential chain. Mantle instead uses the OpenAI Responses protocol and the distinct `bedrock-mantle` signer; its outbound protocol is independent of the Gateway's inbound routes.

## Goals / Non-Goals

- Keep startup and discovery local; use explicit routing and authentication for listed operator invocations.
- Reuse the existing bounded transport, ordered attempt rules and Responses translations.
- Do not add bearer authentication, custom endpoints, unlisted models, saved catalogs, request accounts or new inbound routes.

## Decisions

- Share regional validation and workload credential chain construction with Converse, but validate Mantle targets as bare vendor-qualified model IDs, not Converse profile IDs or ARNs. Availability and capabilities are checked by AWS at invocation time.
- Use the Mantle adapter's regional URL logic and supply the resulting base URL, region and AWS credential provider explicitly. The underlying OpenAI Bedrock client checks credentials eagerly, so create it on the first admitted attempt and cache only successful construction.
- Use `bedrock-mantle` for discovery and `gateway.order` / `gateway.only`. This follows the Gateway convention of using the provider name, not the instance or protocol suffix; the pinned upstream's physical identity is `bedrock-mantle.responses`.
- Classify the native protocol as OpenAI Responses for request translation. Both native inbound subsets use their existing OpenAI Responses mapping, including disabling storage on translated requests. Named instances can select different regions; a provider slug matches all such instances and does not select an individual region.

## Risks / Trade-offs

- A valid configuration can start without AWS access. Missing credentials or model access fail at invocation under the existing attempt rules; deployments must provision IAM and egress independently.
- The existing shared Responses adapter and inbound subset limits still apply. No synthetic fixture establishes live model availability or new provider parity.
