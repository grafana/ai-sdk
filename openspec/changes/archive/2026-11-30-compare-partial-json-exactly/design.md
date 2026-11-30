## Decision

Use one complete JSON decode with `UseNumber` and standard marshaling for the comparison key. Do not replace the published snapshot with the key or change parsing or array element progress.

Pinned `ai` 7.0.183 (`0411a13d`) serializes objects after parsing JavaScript numbers. Go preserves numeric spellings to avoid missing distinct values, so aliases such as `1` and `1.0` or `0` and `-0` can publish separately. Unlike TypeScript, Go ignores object member order.
