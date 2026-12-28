## Context

Upstream baseline: `ai@7.1.14`.

## Decisions

Invalid base64 is returned as an error. Invalid UTF-8 is replaced, as `TextDecoder` does. Nothing is cached, as `GeneratedFile` is a value type.
