## Context

Codex `rust-v0.164.0` uses HTTP Responses for the configured custom provider. Its `env_key` sends a bearer credential and the custom provider does not discover models through the generic OpenAI model list. Codex uses its own model metadata for matching slugs, even after stripping one simple namespace. A served alias that does not match falls back to the shell tool rather than sending the unsupported custom `apply_patch` tool.

## Decisions

- Reuse the page's existing served-model request for OpenCode and Pi. Set the first listed ID as Codex's default and allow another listed ID to replace it. Keep the model ID literal and local to the TOML selection.
- Emit root `model` and `model_provider` keys and a provider at the catalog's `/v1`. Use the existing shell export; no secret in TOML. Do not generate a configuration without a served model.
- Put fixed recording values in the provider's `http_headers`. The CLI marker already works on catalog Responses. For Gateway recording, pair the explicit Codex marker with the native HTTP `Session-Id` header. Reuse the existing singleton checks, private hint snapshot, hash and closed agent dimensions.
- Run the stock, pinned client with exactly the page recipe and a page-issued key on licensed Enterprise. Build runtime compatibility for the proof only from a local merge of #1241 until that PR lands. Keep Cloud mode tests separate from evidence of hosted telemetry delivery.
