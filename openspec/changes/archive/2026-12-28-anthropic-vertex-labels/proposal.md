## Why

Labels for Google Cloud billing attribution are ignored by the Vertex constructors. Closes #1377.

## What Changes

- Send `VertexOptions.Labels` as the `x-vertex-ai-labels` header.

## Capabilities

### New Capabilities

- `anthropic-vertex-labels`: Send `VertexOptions.Labels` as the `x-vertex-ai-labels` header.

## Impact

Direct Vertex Anthropic models only. No live Vertex acceptance is claimed.
