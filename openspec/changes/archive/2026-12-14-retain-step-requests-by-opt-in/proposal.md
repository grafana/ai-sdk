## Why

Recorded steps retain full provider request bodies even when callers only need generation results. In a multimodal tool loop, this can keep large inline attachments live for every step and expose them in application logs or serialized results.

## What Changes

- **BREAKING**: Full-stream step starts and recorded steps no longer keep request bodies by default.
- Allow callers to opt in independently to the provider request body and the effective step's model messages, including on Agent calls.
- Keep raw provider chunks, provider middleware capture, and UI/SSE output independent of step request retention.

## Capabilities

### New Capabilities

### Modified Capabilities

- `stream-text-lifecycle`: Define request retention for step starts and collected results, including their GenerateText and Agent projections.
- `sdk-provider-transport-context`: Make native request bodies opt-in on core steps without changing adapter capture or response headers.

## Impact

The core Go result and option APIs change. No provider, Gateway, or UI wire contract changes.
