## Design

For the supported direct Anthropic models, the registered provider enables
its structured-output beta on function-tool requests. The official SDK
explicitly sends that beta for the corresponding acquisition profile; text
uses only the explicit API version. The recorder checks and preserves the
header rather than substituting it. The exact header remains part of the
offline and mounted comparison.

The original request retains consecutive same-role history. Only mounted
native comparison allows the provider's contiguous plain-text grouping, and
it still requires the exact ordered text blocks and all other request fields.
Report the representation difference, not exact wire parity. Validate local
tool-result types and demonstrate pre-egress rejection after a completed
first tool response using an intercepted, previously recorded input in a test.
