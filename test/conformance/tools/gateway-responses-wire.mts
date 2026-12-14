import assert from "node:assert/strict";

export function responsesWireEvents(sse: string) {
  const frames = sse.split(/\r?\n\r?\n/);
  assert.equal(frames.pop(), "", "unterminated Responses SSE frame");
  return frames.map(frame => {
    const [event, data, ...other] = frame.split(/\r?\n/);
    assert.ok(event.startsWith("event: ") && data?.startsWith("data: ") && !other.length, "unexpected Responses replay framing");
    const payload: unknown = JSON.parse(data.slice(6));
    assert.ok(payload && typeof payload === "object" && "type" in payload, "Responses SSE payload has no type");
    assert.equal(payload.type, event.slice(7), "Responses SSE event name differs from its payload type");
    return payload;
  });
}
