## Context

The previous duration setting was removed because the host supplied a shorter deadline and was expected to own it. A host may instead omit the deadline. The Gateway needs a resource bound that does not replace or extend the incoming context.

## Decisions

- `inference_request_budget` is a positive duration setting for the complete logical inference execution, not a per-model or per-attempt timeout. Derive the context immediately before selection; the same absolute deadline covers every attempt and stream read. The host context still controls HTTP delivery. Use the actual termination cause rather than inferring it from timestamps or committed status.
- Preserve transport, idle and cleanup limits. The expiry cancels cooperating providers immediately, even during a blocked response write. As with other context deadlines, a non-cooperative writer or provider may delay handler return; attempt a terminal response only when delivery is still possible.
- Flush headers after stream setup succeeds. Do not synthesize an SSE event or commit unary success early. Stream setup errors still have an HTTP error status.
- Against the registered Vercel AI SDK commit `768cd3ac4d4940cfe989a32d48dd3701d2ab835e`, Chat and Messages consume SSE after receiving headers and forward a caller abort signal independently of event parsing. The Gateway timer is host policy, not a change to provider request conversion, event encoding, or fallback behavior. Use deterministic Gateway interop tests, not invented provider recordings.

## Migration

Existing host deadlines remain in force. This change does not mark routes as long-running and requires no platform or provider SDK upgrade.
