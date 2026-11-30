# Partial-output equality

These vectors are synthetic V4 text deltas, not provider recordings. Both
runners use JSON output mode. The `go` list contains the exact raw bytes
delivered by Go's `PartialOutputStream()`; the `js` list contains serialized
values from the pinned TypeScript SDK's `partialOutputStream`. Compare the
strings directly: comparing parsed floats in Go would hide the regression.

Repeated members let the input change a value while appending deltas to
one text part. Both decoders use the last value; Go does not rewrite
duplicate members (or other bytes) in a published snapshot. The expectations
intentionally differ for precision loss and object member ordering.
