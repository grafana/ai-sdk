# Design

## Target rather than connection

Keep the folderless ModelCatalog version and secure slot as they are. Add optional `publisher` to the CUE target, so Go and TypeScript can represent omitted values on unrelated providers. Keep a forbidden connection-level field visible to admission; it must not survive a save. Convert the target to the shared typed configured descriptor, retaining omission, then use the shared configuration checks in both admission and request preflight. Missing, empty, or unsupported publishers on Vertex fail without provider I/O; a stored invalid spec uses the fixed catalog configuration error, not its validation details. A no-model catalog can still save its Vertex connection first.

## Routing and blocking

Try the literal listed ID or alias before interpreting anything as unlisted. Split once to find the instance. Split the remainder only for a Vertex instance, reject non-`anthropic` publishers and invalid bare model segments, and check the whole public selector against the same 320-byte limit. Other types keep the entire suffix, including any slashes. No publisher defaults, including for legacy `instance/model` Vertex calls; no Gemini path.

Blocklist entries for Vertex require `anthropic/model` even with unlisted serving disabled. Compare literal duplicates at admission and effective IDs by the pair (publisher, resolved bare model) within the selected instance. Direct providers still compare their literal IDs. A configured target and a qualified selector that identify the same backend both use the same instance's saved credential. Keep the previous typed credential reconstruction, fixed token endpoint, request lifetime, and upstream error boundary.

## Client and provider boundary

The registered Gateway 4.0.157 client at [the pinned source][gateway] forwards its model ID verbatim as a ProviderWire header. The [pinned Vertex Anthropic adapter][vertex] takes the publisher's bare model ID and inserts it under the Anthropic publisher path. The saved selector and publisher-scoped blocklist are intentional Grafana Gateway policy; no client or provider transport changes. The Gateway passes only the bare model ID into the existing Anthropic adapter and adds the publisher as a separate discovery/attempt fact. The stock TypeScript discovery client still normalizes away the Grafana extension; the companion and Go client expose it. Synthetic transport proofs are not live evidence.

[gateway]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/gateway/src/gateway-language-model.ts
[vertex]: https://github.com/vercel/ai/blob/71aa4dd03a840c9a98bc7426402a96fb9fe147c2/packages/google-vertex/src/anthropic/google-vertex-anthropic-provider.ts
