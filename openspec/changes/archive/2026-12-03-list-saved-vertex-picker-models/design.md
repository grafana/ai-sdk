## Listing path

The saved-account picker reuses the existing named, bodyless `available-models` action. The action uses only the checked parent and the selected saved service-account credential. It shares the Vertex listing walker used for discovery and the same admission, fixed OAuth and publisher endpoints, deadline, page/body/cursor bounds, and credential protections as before. Writer requests are live and uncached, even when qualified discovery is disabled. The browser sends no provider credentials and never starts a listing on save or arrival. For Vertex, only opening the list fetches; typing filters an open list without another request. Pending opens share a request; close, revision change or navigation prevents obsolete results from painting the picker.

## Model evidence

Match exact resource names under `publishers/anthropic/models/` to documented invocation IDs for the saved location. The writer mapping includes the discovery mapping and additional IDs where the publisher slug, inference ID and location agree. Google's [Opus 4.6][opus46] card names the bare model and publishes `us-east5`, `europe-west1`, `asia-southeast1`, and `global`. The [Opus 4.8][opus48] and [Sonnet 5.5][sonnet55] cards name their bare IDs at `us`, `eu`, and `global`. For Haiku 4.5, [Google's card][haiku45] identifies the publisher slug and lists `us-east5`, `europe-west1`, and `global`. [Anthropic's Google-managed documentation][claudeids] gives the exact Vertex ID `claude-haiku-4-5@20251001`. The picker returns a documented ID only when the shipped resolver leaves it unchanged; an unverified rewrite such as Opus 5.5 gaining `@latest` is not sufficient. Do not use the [publisher version field][resource] to construct an invocation ID. No model appears without an observed matching row. Unmapped, out-of-location, or unsafe rows are omitted and reported as partial. Distinguish a valid empty listing, a first-page refusal, and an incomplete listing with usable IDs. Manual entry remains exact and works on all listing outcomes. The picker writes a bare model with publisher `anthropic` on its target, or a publisher-qualified blocklist entry.

The existing inference entitlement boundary applies regardless of list contents. Explicit health still reads only one publisher page and leaves Vertex targets unchecked; no model, count-token, project IAM, or commerce endpoint is used. Qualified discovery keeps its mappings, opt-in, probe eligibility and cache rules; the writer's larger mapping is not a change to client discovery.

## Upstream reference

Registered Gateway 4.0.157 at `71aa4dd03a840c9a98bc7426402a96fb9fe147c2` reads `GET /config` in [gateway-fetch-metadata.ts][upstream]; the writer action is a Grafana extension, not a change to that client contract. The provider snapshot here is a bounded synthetic listing using Google's [documented response shape][listing], not a live recording or evidence of entitlement.

[listing]: https://docs.cloud.google.com/vertex-ai/docs/reference/rest/v1beta1/publishers.models/list
[resource]: https://docs.cloud.google.com/gemini-enterprise-agent-platform/reference/rest/v1beta1/publishers.models
[opus46]: https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/opus-4-6
[opus48]: https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/opus-4-8
[haiku45]: https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/haiku-4-5
[claudeids]: https://platform.claude.com/docs/en/build-with-claude/claude-models-on-google-cloud/google-managed#api-model-ids
[sonnet55]: https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/sonnet-5-5
[upstream]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/gateway/src/gateway-fetch-metadata.ts
