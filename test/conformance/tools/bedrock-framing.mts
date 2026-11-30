import { crc32 } from "node:zlib";
import { EventStreamCodec } from "@smithy/eventstream-codec";

const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
const encoder = new TextEncoder();
const codec = new EventStreamCodec(bytes => utf8.decode(bytes), value => encoder.encode(value));

const minFrameLength = 16;
const maxFrameLength = 16 * 1024 * 1024;
const maxFixtureLine = 1024 * 1024;
const maxEventTypeBytes = 32767;
const maxJSONDepth = 10000;

function checkEventType(name: string): void {
  if (!name || !name.isWellFormed() || Buffer.byteLength(name) > maxEventTypeBytes) {
    throw new Error("invalid or oversized :event-type string");
  }
}

function checkFixtureLine(bytes: number): void {
  if (bytes >= maxFixtureLine) throw new Error("event-stream fixture line exceeds size limit");
}

function checkHeaderBounds(frame: Buffer): void {
  const end = 12 + frame.readUInt32BE(4);
  const names = new Set<string>();
  let i = 12;
  while (i < end) {
    const nameLength = frame[i++];
    if (i + nameLength >= end) throw new Error("truncated event-stream header name or type");
    const name = utf8.decode(frame.subarray(i, i + nameLength));
    if (names.has(name)) throw new Error("duplicate event-stream header name");
    names.add(name);
    i += nameLength;
    const type = frame[i++];
    switch (type) {
      case 0: case 1: break;
      case 2: i += 1; break;
      case 3: i += 2; break;
      case 4: i += 4; break;
      case 5: case 8: i += 8; break;
      case 6: case 7:
        if (i + 2 > end) throw new Error("truncated event-stream header length");
        i += 2 + frame.readUInt16BE(i);
        break;
      case 9: i += 16; break;
      default: throw new Error(`unknown event-stream header value type ${type}`);
    }
    if (i > end) throw new Error("truncated event-stream header value");
  }
}

function frameToFixtureLine(frame: Buffer): string {
  checkHeaderBounds(frame);
  const { headers, body } = codec.decode(frame);
  const messageType = headers[":message-type"];
  if (messageType?.type !== "string" || messageType.value !== "event") {
    throw new Error("cannot record a frame without :message-type=event in an event-only fixture");
  }
  const eventType = headers[":event-type"];
  if (eventType?.type !== "string") throw new Error("expected a string :event-type header");
  checkEventType(eventType.value);
  const payload = utf8.decode(body);
  checkJSONPayload(payload);
  const line = `{${JSON.stringify(eventType.value)}:${payload.replace(/[\r\n]/g, " ")}}`;
  checkFixtureLine(Buffer.byteLength(line));
  return line;
}

function checkJSONPayload(payload: string): void {
  try {
    JSON.parse(payload);
  } catch (cause) {
    throw new Error("invalid JSON payload", { cause });
  }
  if (!/^[ \t\r\n]*\{/.test(payload)) throw new Error("expected a JSON object payload");
  let depth = 1;
  let inString = false;
  for (let i = 0; i < payload.length; i++) {
    const ch = payload[i];
    if (ch === '"') inString = !inString;
    else if (inString) {
      if (ch === "\\") i++;
    } else if (ch === "{" || ch === "[") {
      if (++depth > maxJSONDepth) throw new Error("event-stream fixture exceeds JSON nesting limit");
    } else if (ch === "}" || ch === "]") depth--;
  }
}

export async function captureBedrockFixture(stream: ReadableStream<Uint8Array>): Promise<string> {
  const reader = stream.getReader();
  const lines: string[] = [];
  const prelude = Buffer.alloc(12);
  let frame = prelude;
  let filled = 0;
  let offset = 0;
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      for (let i = 0; i < value.length; ) {
        const milestone = frame === prelude && filled < 4 ? 4 : frame.length;
        const size = Math.min(milestone - filled, value.length - i);
        frame.set(value.subarray(i, i + size), filled);
        filled += size;
        i += size;
        if (filled !== milestone) continue;
        if (frame === prelude) {
          const length = prelude.readUInt32BE();
          if (length < minFrameLength) throw new Error(`invalid frame length ${length}`);
          if (length > maxFrameLength) throw new Error(`frame length ${length} exceeds limit ${maxFrameLength}`);
          if (filled < prelude.length) continue;
          if (prelude.readUInt32BE(4) > length - minFrameLength) throw new Error("headers length exceeds frame size");
          if (crc32(prelude.subarray(0, 8)) !== prelude.readUInt32BE(8)) throw new Error("prelude checksum mismatch");
          frame = Buffer.alloc(length);
          frame.set(prelude);
        } else {
          lines.push(frameToFixtureLine(frame));
          offset += frame.length;
          frame = prelude;
          filled = 0;
        }
      }
    }
    if (filled !== 0) throw new Error(`incomplete frame at end of stream (${filled} bytes)`);
    if (lines.length === 0) throw new Error("empty event-stream body");
    return lines.join("\n") + "\n";
  } catch (cause) {
    void reader.cancel().catch(() => {});
    throw new Error(`frame ${lines.length + 1} (byte ${offset}): ${cause}`, { cause });
  } finally {
    reader.releaseLock();
  }
}

function isLineWhitespace(ch: string | undefined): boolean {
  return ch === " " || ch === "\t" || ch === "\r";
}

function skipLineWhitespaceBackwards(text: string, end: number): number {
  while (isLineWhitespace(text[end])) end--;
  return end;
}

export function replayBedrockFixture(fixture: Buffer, path: string): Buffer {
  const frames: Uint8Array[] = [];
  for (let start = 0, line = 1; start < fixture.length; line++) {
    const newline = fixture.indexOf(0x0a, start);
    const end = newline === -1 ? fixture.length : newline;
    const bytes = fixture.subarray(start, end);
    start = end + 1;
    try {
      checkFixtureLine(bytes.length);
      const text = utf8.decode(bytes);
      const match = /^[ \t\r]*\{[ \t\r]*("(?:[^"\\\u0000-\u001f]|\\.)*")[ \t\r]*:/.exec(text);
      let close = skipLineWhitespaceBackwards(text, text.length - 1);
      if (!match || text[close] !== "}") throw new Error("expected an object with one event type");
      const eventType: string = JSON.parse(match[1]);
      checkEventType(eventType);
      const start = match[0].length;
      close = skipLineWhitespaceBackwards(text, close - 1);
      let payloadStart = start;
      while (isLineWhitespace(text[payloadStart])) payloadStart++;
      const payload = text.slice(payloadStart, close + 1);
      checkJSONPayload(payload);
      frames.push(codec.encode({
        headers: {
          ":message-type": { type: "string", value: "event" },
          ":event-type": { type: "string", value: eventType },
          ":content-type": { type: "string", value: "application/json" },
        },
        body: encoder.encode(payload),
      }));
    } catch (cause) {
      throw new Error(`${path}:${line}: ${cause}`, { cause });
    }
  }
  if (frames.length === 0) throw new Error(`${path}:1: empty event-stream fixture`);
  return Buffer.concat(frames);
}
