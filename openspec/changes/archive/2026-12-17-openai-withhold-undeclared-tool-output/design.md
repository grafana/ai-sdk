## Decision

Check the already-built declaration map before allocating a tool block or emitting its first event. The pinned V4 tool-input-start shape provides a name, ownership and encoding but not a native tool type. Pinned @ai-sdk/openai 4.0.134 can normalize native JSON tool input with the same shape as function input. Both ingress adapters accept only function declarations and already reject explicit provider ownership and text encoding; this change closes the declaration timing gap without altering provider normalization or final argument validation.
