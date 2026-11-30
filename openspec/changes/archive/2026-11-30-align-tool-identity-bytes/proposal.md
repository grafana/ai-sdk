## Why

Tool fingerprints and local approval signatures hash bytes, not abstract JSON values. Go's fingerprint encoding diverges from the registered TypeScript implementation, and Go's approval tuple encoder corrupts literal backslash-u text.

## What Changes

- Encode fingerprint values with TypeScript string, number and object-key rules where the conversion preserves the schema's meaning; reject lossy numeric conversions.
- Encode the v1 approval tuple as a JSON string array without changing the Go input digest, the guarded legacy verification path, or signing eligibility.
- Document rebaselining and in-flight approval migration without automatic trust or re-signing.

## Capabilities

### New Capabilities
- `tool-fingerprints`: Define the digest and trust-baseline contract for tool definitions.

### Modified Capabilities
- `tool-approval-orchestration`: Specify the two supported signature payloads and the scope of TypeScript parity.

## Impact

Core tool-definition fingerprints and approval signature values can change; public APIs, message shapes, and tool policy do not.
