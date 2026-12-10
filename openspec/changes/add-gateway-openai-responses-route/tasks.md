## 1. Host error writer and protocol

- [x] 1.1 Add `NewHostErrorWriter` to `ai-gateway/openai/responses`, with the four category documents; verify a table test covers each category and an unknown one
- [x] 1.2 Add `clientagent.Responses` and cover it where the other protocols are listed; verify the client agent ingress test passes

## 2. Manifest

- [x] 2.1 Add the two paths and the `ModelCatalog/responses` permission to `ai-gateway/kinds/manifest.cue`; add `ModelCatalog/responses` to `aigateway:modelinvoker`; verify `mise run generate-ai-gateway-kinds` runs
- [x] 2.3 Update `manifestdata/manifest_test.go` (subresource table, `modelinvoker` kinds) and `openspec/specs/gateway-model-catalog-kind/spec.md` (Catalog roles); verify the tests pass
- [x] 2.2 Commit the regenerated `aigateway_manifest.go` and `src/app-sdk-manifest.json`; verify the committed manifest declares thirteen routes

## 3. Route table

- [x] 3.1 Add the `responsesPath` wrapper and two route entries, and pass the handler from `gateway.go`; verify the route table matches the manifest
- [x] 3.2 Update every caller of `productionRoutes`; verify `go vet ./...` passes in `ai-gateway`
- [x] 3.3 Add route table scenarios for the new entries, including another method and a refused caller; verify they pass and that the refused caller test fails without the writer

## 4. Test host evidence

- [ ] 4.1 Add Responses scenarios under `ai-gateway/test/platformhost` with a fake provider: unary, streaming, tool call and continuation, refused caller, missing `store`; verify they pass with the official `openai-go` client
- [ ] 4.2 Add the credential isolation scenario; verify the fake provider never sees the inbound token and the test fails if the header is forwarded
- [ ] 4.3 Add the incremental streaming and route deadline scenarios; verify the provider request is canceled at the deadline
- [ ] 4.4 Add a Node `openai` client scenario through the test host; verify `mise run test-openai-responses-codec` or its route counterpart passes

## 5. Documentation

- [ ] 5.1 Add a Responses guide beside `docs/guides/openai-chat-completions.md` with the route, `store: false`, the limits and the resend behaviour, and link it from `docs/README.md` and the Gateway README
- [ ] 5.2 Update `docs/concepts/gateway-architecture.md` (the line saying `/v1/responses` is not a registered route, the route lists and diagrams) and `docs/concepts/gateway-glossary.md`; verify `docs-lint` passes
- [ ] 5.3 Add `'responses'` to the route actions in `ai-gateway/tests/catalog-routes.spec.ts:137` and to `ai-gateway/test/nativeproxy/proxy.go` if it lists routes; note in the release text that Editors get `403` on the catalog route until roles are synced; verify it passes

## 6. Validation

- [ ] 6.1 Run Gateway tests with `-race`, `go vet`, `golangci-lint`, `git diff --check` and `openspec validate --strict`; verify they pass
- [ ] 6.2 Run `mise run parity-check` and the module boundary check; verify they pass
