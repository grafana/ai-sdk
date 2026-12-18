# Design

## Context

Responses can report `response.failed` with an empty error message and an `incomplete_details` reason such as `max_output_tokens`. The pinned SDK treats the error as a native event when the envelope is valid, irrespective of the projected finish reason.

## Decisions

Expose the native error as a provider part and use the mounted route's existing terminal error path. It classifies from the legacy outer error, emits the fixed public failure response, and does not consume a later usage-bearing finish. Do not add a public field or change the mapping for a length-only finish. Malformed native errors remain decode errors and do not contribute partial native finish data.

## Verification

Replay synthetic provider events through the actual adapter and mounted route. Verify the terminal event, absence of later usage and an unchanged public projection for legacy outer evidence.
