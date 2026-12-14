## 1. Provider and SDK

- [x] 1.1 Use a pinned Anthropic replay and focused transport tests to prove opt-in pings, raw ordering and unchanged unary and native request bodies.
- [x] 1.2 Add typed provider and orchestration pings. Test passthrough, timeout behavior, suppression of tool parts, empty output and unchanged UI SSE with the pinned frontend parser.
- [x] 1.3 Verify observability forwards pings without counting them as output.

## 2. Gateway and verification

- [x] 2.1 Verify the Gateway runtime discards pings without changing stream lifecycle or idle timeout.
- [x] 2.2 Remove the provider shape exception and verify parity, affected modules and strict OpenSpec validation.
