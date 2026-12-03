## Why

A saved Vertex connection is a project, location and credential, not a model publisher. The catalog editor and discovery need to make publisher selection visible instead of treating Vertex as an implicit synonym for Anthropic.

## What Changes

- Present Google Vertex AI as a connection; select Anthropic (Claude) on each Vertex primary or fallback.
- Write the publisher separately from the bare native model ID. Store blocklist entries as `anthropic/<model>`.
- Publish eligible inventory hints as `<instance>/anthropic/<model>`. Keep named public IDs and aliases, explicit listing-only health, and non-Vertex behavior unchanged.

## Impact

The old two-part unlisted Vertex syntax is not a compatibility alias. This is a Gateway catalog contract change, not a Claude SDK or upstream client protocol change. Other Vertex publishers are out of scope.
