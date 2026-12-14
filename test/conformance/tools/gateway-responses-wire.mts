import assert from "node:assert/strict";
import { officialResponseLimit } from "./official-profile.mts";

export async function captureResponsesWire(response: Response) {
  assert.ok(response.body, "Responses SSE body missing");
  const reader = response.body.getReader();
  try {
    const chunks: Uint8Array[] = [];
    let size = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      assert.ok(size <= officialResponseLimit, "Responses wire exceeded the capture limit");
      chunks.push(value);
    }
    return responsesWireEvents(new TextDecoder("utf-8", { fatal: true }).decode(Buffer.concat(chunks, size)));
  } finally {
    void reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

function responsesWireEvents(sse: string) {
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
