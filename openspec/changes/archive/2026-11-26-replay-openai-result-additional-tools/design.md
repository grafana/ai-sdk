## Context

At the registered `71aa4dd0` target (ai 7.0.184, @ai-sdk/openai 4.0.125), the Responses converter inserts an item after an ordinary function result or after each applicable child of a grouped wrapper. The options namespace permits unrelated fields; tool definitions and custom formats are strict. Both Go HTTP entrypoints use the same request builder, and core already forwards supplied model messages across steps.

## Decisions

- Expose a typed `AdditionalTools` slice on `OpenAIPartOptions`. Nil omits it; an explicit empty slice suppresses fallback to OpenAI when Azure is active.
- Validate typed and raw selectors together. Resolve by type/name against request tools and send only canonical definitions. Reuse function schema preparation, narrow namespaces to requested members, and never reload a tool that would bypass request restrictions.
- Keep the existing function output first and grouped child items in wrapper-index order. Deduplicate within one item, not across independent result positions. Deduplicate replay warnings per request.
- Leave request-tools omission, positioned system-message updates, and discovery matching unchanged. Core execution eligibility stays controlled by the application tool registry.

## Evidence

Synthetic native HTTP captures prove ordering, canonical registered definitions, validation and warnings for both transports. Multi-step core tests verify option forwarding and local execution eligibility. They do not establish live-provider acceptance.
