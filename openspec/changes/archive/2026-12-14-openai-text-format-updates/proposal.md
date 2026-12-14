## Why

Changing a structured-output schema rewrites the OpenAI request prefix and loses preserved reasoning. Issue #816 tracks positioned format updates, a stable initial wire format, and cache comparison diagnostics already present in the registered upstream.

## What Changes

- Add typed request `textFormat` and system-message `textFormatUpdate` options.
- Share configuration-update validation with reasoning effort updates, including adjacency and sampling behavior.
- Serialize cache comparison IDs and return prompt cache diagnostics in unary and terminal stream metadata.
- Keep core output validation attached to the current output schema.

## Capabilities

### Modified Capabilities

- `openai-responses-provider`: positioned/stable formats and prompt cache comparison.

## Impact

OpenAI Responses and adapters using it, including Azure and Mantle. Existing Mantle capability restrictions remain. No dependency or baseline upgrade, new stream part, or provider recording.

## Non-goals

Positioned additional tools (#447), prompt-cache prewarm/TTL (#606), and expanded Mantle model capability claims.
