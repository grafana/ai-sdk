## 1. Item status

- [x] 1.1 Hold a finished text item's close events until the next item or the finish, and set the item status from the finish. Verified by `go test ./openai/responses/` (length, content filter, stop and text-then-tool cases fail without the change).
- [x] 1.2 Mark the last message of an incomplete unary response `incomplete`. Verified by the unary length assertion in `TestUnary`.
- [x] 1.3 Run `go test -race ./openai/... ./pkg/internal/gateway/...`, `go vet` and `golangci-lint`. All pass.
