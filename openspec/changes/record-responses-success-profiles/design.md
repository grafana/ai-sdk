## Context

The #1176 recorder already guards the official Responses origin and loopback
SDK, performs staged publication, and independently validates output-limited
streams. Existing mounted cases use older provider-adapter tapes rather than
official SDK acquisitions. See the 16 Dec Gateway compatibility delivery plan.

## Decisions

- Keep a separate static completed case catalog under the same explicit
  profile. Reuse the native proxy, timeout, screening, pin and staged writer.
  The proxy independently derives the only admissible next native request
  from its screened native observation; the SDK driver derives the same
  request from its own checked SDK output. No proxy header forwarding,
  user-defined prompts, user-defined tools or host overrides.
- Use a stateless two-turn tool conversation. The first request forces one
  strict function; the second replays the function call with its original
  `call_id` and exact arguments, supplies a fixed local result under that
  same `call_id`, and disables further calls. No `previous_response_id`,
  assistant item reference or external tool execution.
- Validate completed events separately from the incomplete scenario. Each
  exchange has one output item, reconstructed from its ordered deltas, and
  one completed terminal. Observe SDK delta snapshots and the final SDK
  response separately: the SDK can reconstruct a final value even after
  incremental evidence is lost. Compare the SDK's parsed function arguments
  or schema result with native JSON validated independently against the strict
  declaration. Reject duplicate JSON members in completed native events and
  in function arguments and structured output rather than keeping only the last
  value. Screen decoded string tokens, including nested strings, before relay.
- Use the existing acquisition metadata and direct replay server. Validate
  saved observations against raw bytes, then exercise the pinned SDK
  again and verify its exact replay requests. Publication and audit share the
  same file limits, including cumulative SDK snapshots. A future mounted row can
  consume the same tapes and requests, but needs its own mounted proof.

## Risks / Trade-offs

A valid native Responses stream outside the narrow public scenarios is rejected
rather than coerced to match. A new pin or profile revision must be reviewed
before its old captures count again. The offline suite uses only local test
doubles and existing immutable corpus evidence; it cannot attest the
availability or behavior of an authorized future live call.
