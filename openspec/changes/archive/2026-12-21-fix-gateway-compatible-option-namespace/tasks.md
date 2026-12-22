## 1. Namespace helper

- [x] 1.1 Add `Target.CompatibleNamespace` and use it in the Chat, Responses and Messages translators. Verified by `go test ./openai/... ./anthropic/...`.
- [x] 1.2 Add table cases for an unnamed compatible target and a hyphenated name, and an end-to-end Chat test against the real compatible provider for empty, `vendor`, `custom-vendor`, `vendor.chat` and `my_vendor`. The new cases fail on `main` for the empty, hyphen and underscore names.
- [x] 1.3 Run `go test -race`, `go vet` and `golangci-lint`. All pass, and a local Gateway with an unnamed compatible provider returns no warning on Chat or Responses.
