# Partial-output equality

Synthetic V4 text deltas exercise the Go and pinned TypeScript public partial
streams. Compare the `go` entries as raw bytes to catch lost integer precision;
the `js` entries are serialized JavaScript values. Repeated names let a later
delta replace a value without rewriting the input. Go preserves the original
number spellings and ignores member order; TypeScript compares serialized
objects after parsing JavaScript numbers.
