## Decision

Use the current request's validated function names, the normalized execution marker, and the tool-input encoding to gate output. An unsupported call takes the adapter's existing upstream-error path rather than opening a client block or finishing successfully.

The pinned V4 contract (@ai-sdk/provider 4.0.40) supplies ownership and optional input encoding, but does not identify the native tool type. @ai-sdk/anthropic 4.0.120 marks server tools as provider-executed; @ai-sdk/openai 4.0.134 uses text encoding for custom tool deltas and JSON-shaped input for several other native tool types. Messages does not declare those native types, and opaque metadata is not a source of tool authority. This is a Gateway subset boundary, not a change to provider normalization.
