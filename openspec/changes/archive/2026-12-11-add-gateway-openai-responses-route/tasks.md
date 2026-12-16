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

- [x] 4.1 Add Responses scenarios in `pkg/internal/gateway` with a fake provider: unary, streaming, refused caller, missing `store`, through the official `openai-go` client on both routes; verify they pass
- [x] 4.2 Add a tool call and continuation scenario (the Anthropic fake has a tool use mode)
- [x] 4.3 Add the credential isolation scenario; verify the fake provider never records the inbound token
- [x] 4.4 Add the incremental streaming scenario and caller cancel reaching the provider; verify the provider request is canceled
- [x] 4.5 Exercise the route deadline through the host's RouteDeadline setting (300ms, not the real 60 seconds, the same code path): provider request is canceled before output and mid stream; a mid stream deadline currently ends the stream without a terminal event, which waits on the #1171 termination design
- [x] 4.6 Add a Node `openai` client scenario through the plugin host (`route.test.ts`, run by `mise run test-openai-responses-codec`); the Node tests pass

## 5. Documentation

- [x] 5.1 Add a Responses guide beside `docs/guides/openai-chat-completions.md` with the route, `store: false`, the limits and the resend behaviour, and link it from `docs/README.md` and the Gateway README
- [x] 5.2 Update `docs/concepts/gateway-architecture.md` (the line saying `/v1/responses` is not a registered route, the route lists and diagrams) and `docs/concepts/gateway-glossary.md`; verify `docs-lint` passes
- [x] 5.3 Add `'responses'` to the route actions in `ai-gateway/tests/catalog-routes.spec.ts:137` (the Playwright suite needs the pinned Grafana image and was not run); `test/nativeproxy/proxy.go` lists no routes. Note in the release text that Editors get `403` on the catalog route until roles are synced; verify it passes

## 6. Validation

- [x] 6.1 Run Gateway tests with `-race`, `go vet`, `golangci-lint`, `git diff --check` and `openspec validate --strict`; verify they pass
- [x] 6.2 Run `mise run parity-check` and the module boundary check; verify they pass
