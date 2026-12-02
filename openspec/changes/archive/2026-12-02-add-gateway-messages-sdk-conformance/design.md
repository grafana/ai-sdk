## Approach

Use the shared inbound runner and the platform test host. Register Messages rows
apart from the Chat inventory. Use the same pinned SDK against the immutable native
Anthropic inputs and the mounted route for text cases. Compare content, stop reason,
and token counts, while asserting the Gateway's canonical catalog ID separately
from the native model. Check client requests and provider requests independently.

The Vercel reference is the registered `@ai-sdk/anthropic` package; its provider/UI
output is not the inbound Messages oracle. Reuse the registered unary text input
and the recorded text SSE input without changing either transcript. The parallel
flag translation, interleaving, interruption, and refusals use synthetic evidence.
For streamed continuation the two SDKs send the same explicit function schema,
and the native request includes Anthropic's eager-input streaming default
from the registered provider baseline.

Both selected SDKs can put an API key in a bearer header. For the header-only
negative, explicitly omit Authorization and verify the emitted headers without
logging any credential. The test host's rejection isn't a deployed Grafana
status assertion. Use the same streamed response for SDK consumption and the
wire terminal check so an SDK that stops reading at an error cannot mask an
unexpected success frame.
