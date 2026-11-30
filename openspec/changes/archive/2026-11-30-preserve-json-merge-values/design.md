## Reference

The registered `ai@7.0.179` implementation uses `mergeObjects` for UI metadata and step provider options. At levels where both values are objects, it retains base properties and ignores override members named `__proto__`, `constructor`, or `prototype`. It does not traverse newly assigned or replaced values. Arrays and member-level nulls replace prior values.

## Go boundary decisions

The shared implementation operates on decoded objects. Both consumers preserve Go number tokens while decoding; no JavaScript rounding or bounds are applied to opaque JSON. The reader retains its existing absent-update no-op, first-update copy, and non-object replacement behavior. This is an intentional deviation for top-level non-object values: the pinned TypeScript reader ignores a top-level null and passes non-null values (including arrays and scalars) through object-overlay rules when metadata already exists. The reader still requires complete JSON values when combining existing metadata and an update; this is not a new validation or sanitization boundary.

Provider adapters retain their existing typed/raw namespace policies and nil fast paths. No provider API, SSE serialization, or partial tool-input parsing changes.
