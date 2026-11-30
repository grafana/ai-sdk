## Context

Both pinned upstream providers use the provider-utils 5.0.85 event-source response handler with eventsource-parser 3.1.1. The HTML stream grammar discards incomplete EOF events, allows three kinds of line ending and concatenates data fields with LF. Fixture lines cannot carry embedded framing.

## Decisions

- A private shared Go reader returns data bytes without normalizing malformed UTF-8, so Grafana can keep rejecting malformed wire payloads. It does not interpret event names, JSON, finish reasons or sentinels.
- The TypeScript recorder uses the pinned parser, validates capture completeness separately and uses the existing transaction only after successful conversion. It rejects lines that would exceed the existing Go fixture replay scanner and rejects names that would introduce SSE line breaks or change Anthropic replay dispatch. Anthropic capture requires a single unambiguous top-level `type` matching the event name because Go and JavaScript can resolve duplicate members differently. It replaces literal LF in validated JSON with spaces rather than re-serializing JSON.
- A CR alone terminates a line. The pinned parser defers a terminal CR until another feed and the pinned stream wrapper does not flush it. Go follows the standard; recording refuses a bare terminal CR that newly dispatches an event because the pinned SDK did not see that event. The recorder also rejects invalid UTF-8 and ambiguous initial BOM prefixes instead of treating replacement or chunk-dependent decoder behavior as captured provider data.
- The pinned parser's 64 MiB setting checks pending JS string buffers across feeds. Neither a hard event-size cap nor an exact byte-versus-character approximation is introduced by this change.

## Proof

Share one transport corpus across Go, TypeScript capture and compatible pinned-handler cases. Exercise transport fragmentation independently of recorded provider fixtures.
