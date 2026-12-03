## Why

The saved Vertex picker browses an Anthropic publisher catalogue. A local model-and-region allowlist hides valid entries without establishing whether the writer's project can invoke any of them.

## What Changes

Suggest valid model IDs from the bounded live listing without an allowlist or location filter. Use the same Vertex ID resolver as invocation and blocklists: known aliases resolve to their canonical IDs, while other IDs pass through literally. Keep client discovery and explicit health unchanged.

## Impact

No new route or permission. Suggestions are catalogue entries, not a declaration of region, project access or model usability.
