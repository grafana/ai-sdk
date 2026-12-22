## 1. Request mapping

- [x] 1.1 Map `developer` messages to system messages under the `system` ordering rule. Verified by `go test ./openai/chatcompletions/` (the new cases fail on `main`).
- [x] 1.2 Accept tool text-part arrays and refuse other parts. Verified by the same test.
- [x] 1.3 Run `go test -race ./openai/... ./pkg/internal/gateway/...`, `go vet` and `golangci-lint`. All pass.
