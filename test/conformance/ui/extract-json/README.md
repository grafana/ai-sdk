# ExtractJSON stream tails

`input.json` contains synthetic V4 text parts, not recorded provider data.
`expected.json` records start/end order and exact reconstructed text in start
order, independent of individual delta sizes. The pinned TypeScript middleware
verifies these expectations in
[`extract-json-stream.test.ts`](../../../integration/extract-json-stream.test.ts).
That test also assembles messages from the Go test server's SSE response. The
Go conformance test replays the same input through Go's UI stream and compares
the same projection after separately JSON-encoding each chunk.
