## Context

Reference: `@ai-sdk/openai@4.0.130`, `ai@7.1.1`, vercel/ai `768cd3ac4d4940cfe989a32d48dd3701d2ab835e` from `test/conformance/upstream.yaml`. Compared Responses options, input conversion, language model, API schema, text-format normalization, and matching converter/model tests. The baseline tests cover effort updates but lack explicit text-format and cache-comparison cases, so add synthetic public-provider request/metadata differential evidence. This is provider-implementation work; existing coverage is mixed.

## Decisions

Use `OpenAIResponsesTextFormat` with a typed `text`/`json_schema` discriminator, raw JSON schema, and optional strict/description. Validate the same schema-name constraints as upstream. Normalize only the selected wire schema; do not normalize or rewrite the current core output schema when the initial wire format is overridden. Core GenerateText and StreamText already validate their own Output; no new core policy is required.

Read both message updates together under the active namespace, falling back to openai only when that namespace is absent. Emit one configuration item with optional reasoning and text blocks. Text-only updates must not reset effective reasoning effort. Existing capability and automatic-compaction/truncation restrictions apply, including Mantle IDs without verified configuration-update support.

Convert `comparisonResponseId` to `comparison_response_id` at the HTTP boundary. Preserve valid diagnostics fields with upstream snake_case names under `promptCacheDiagnostics`, omit null/absent diagnostics, and strip unknown fields as upstream parsing does. Follow the existing Go response-metadata convention of omitting malformed extensions; document this coverage boundary rather than claiming invalid-response parity.

## Evidence and risks

Use synthetic HTTP/unit/public-output tests plus generated snapshots from the pinned TypeScript provider. Do not fabricate recorded/upstream provider inputs. Existing replay checks guard unchanged default behavior. No live API or cache-hit performance claim. The differential exposed a pre-existing
catalog difference for gpt-5.6 configuration updates; this packet leaves catalog
work to #974 / draft #1115 and uses gpt-4.1 for the shared unsupported-model case.
Response-level diagnostics are exposed by Go generation/stream metadata and do not
add a UI chunk or change frontend SSE serialization.
