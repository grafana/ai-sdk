## Why

#1349: when a Responses stream stops at `max_output_tokens`, the Gateway keeps the response `status: "incomplete"` but sends the cut-off message item as `status: "completed"`, where native OpenAI sends `incomplete`. A client that checks item status cannot tell the message was cut off.

## What Changes

- When the response ends `incomplete` (`max_output_tokens` or `content_filter`), the message item that was the last output item has `status: "incomplete"` in its `response.output_item.done` event, in the terminal response and in a unary response.
- The stream holds a finished text item's close events until the next item starts or the finish arrives, because the finish reason is not known earlier. A failure releases them as `completed`, as before.
- Other items keep `completed`: a function call is only emitted with complete validated arguments, and reasoning items carry no status.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `gateway-openai-responses-codec`: `Responses terminal events` gains the item status rule.

## Impact

- `ai-gateway/openai/responses` stream encoder and unary mapping, and their tests. No route, manifest or provider change.
- Evidence limit: no recorded output-limited OpenAI stream exists in the repo. The native behavior is the one reported in #1349 for gpt-4.1-mini, and the recorded replay case from #1290 will cover it.
