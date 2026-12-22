# Why

Native Chat providers can send an assistant-role chunk containing response identity before any text or tool progress. The Gateway waited for that later progress, so clients could not observe the response start while the upstream was paused.

## What Changes

- Flush the opening Chat assistant-role chunk when the provider first supplies native response identity, without waiting for content or finish.
- Keep the public identity stable and retain the existing late-metadata extension.

## Capabilities

### Modified Capabilities

- `gateway-openai-chat-completions-adapter`: opening chunk and identity timing.
