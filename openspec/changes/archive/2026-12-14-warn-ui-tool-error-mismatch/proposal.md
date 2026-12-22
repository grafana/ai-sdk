## Why
Redacted tool errors change the history when UI messages are converted back to model messages. Reasoning from a later step can bind to the original error and cause preserved-thinking history rejection. Issue #811 requests the warning already present upstream.

## What Changes
- Add an optional synchronous UI stream warning callback using provider.Warning.
- Report the first mismatched application tool call once when later-step reasoning is emitted.
- Keep warnings off the wire and document the Go reporting adaptation.

## Capabilities
### New Capabilities
- `ui-tool-error-warnings`: report history-sensitive tool error redaction.

### Modified Capabilities
None.

## Impact
UI stream conversion, public stream options, focused tests, and error-handling documentation.

## Non-goals
Global logging, warning chunks, altered tool error redaction, changed model history, and provider execution semantics.
