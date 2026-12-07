## Why

Bedrock Converse turns a synthetic `json` tool's input into caller-visible unary text. Replacing separator escapes after JSON encoding can also rewrite a literal backslash-u sequence and produce invalid JSON.

## What Changes

- Preserve real U+2028/U+2029 as characters in unary JSON-tool text without changing literal backslash-u sequences.
- Keep the synthetic tool result as text with a unified `stop` finish reason.
- Leave native output, streaming, and JSON-instruction extraction unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `bedrock-provider`: specify unary JSON-tool string escaping and finish behavior.

## Impact

Only unary Bedrock Converse text produced from the injected `json` tool. No public API, dependencies, or request changes.
