## Why

Bedrock decodes the selected namespace into two representations and reconciles their field names. Capture extensions as part of the same decode as the known fields.

## What Changes

- Decode known options and capture additional raw members in one struct decode.
- Keep canonical typed names, request placement, budget overrides, and metadata validation. Do not specify separate casing or duplicate-member behavior.

## Capabilities

### Modified Capabilities

- `bedrock-provider`: clarify the boundary between typed options, metadata keys, and raw pass-through.

## Impact

Converse and ConverseStream option decoding only. No new public option, dependency, namespace resolution, or request precedence change.
