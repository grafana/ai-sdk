import { crc32 } from "node:zlib";
import { EventStreamCodec, HeaderMarshaller } from "@smithy/eventstream-codec";

const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
const encoder = new TextEncoder();
const decodeUTF8 = (bytes: Uint8Array) => utf8.decode(bytes);
const encodeUTF8 = (value: string) => encoder.encode(value);
const codec = new EventStreamCodec(decodeUTF8, encodeUTF8);
const headerMarshaller = new HeaderMarshaller(decodeUTF8, encodeUTF8);

const minFrameLength = 16;
const maxFrameLength = 16 * 1024 * 1024;
const maxFixtureLine = 1024 * 1024;
const maxEventTypeBytes = 32767;

function checkEventType(name: string): void {
  if (!name || !name.isWellFormed() || Buffer.byteLength(name) > maxEventTypeBytes) {
    throw new Error("invalid or oversized :event-type string");
  }
}

function checkFixtureLine(bytes: number): void {
  if (bytes >= maxFixtureLine) throw new Error("event-stream fixture line exceeds size limit");
}

function decodeHeaders(bytes: Uint8Array) {
  const isolated = new Uint8Array(bytes);
  try {
    const headers = headerMarshaller.parse(new DataView(isolated.buffer));
    const prototype = Object.getPrototypeOf(headers);
    if (prototype !== Object.prototype) {
      Object.defineProperty(headers, "__proto__", { value: prototype, enumerable: true });
    }
    if (headerMarshaller.format(headers).length !== bytes.length) {
      throw new Error("duplicate or unrepresentable header");
    }
    return headers;
  } catch (cause) {
    throw new Error(`invalid event-stream headers: ${cause}`, { cause });
  }
}

function frameToFixtureLine(frame: Buffer): string {
  const checksumOffset = frame.length - 4;
  if (crc32(frame.subarray(0, checksumOffset)) !== frame.readUInt32BE(checksumOffset)) {
    throw new Error("message checksum mismatch");
  }
  const headerEnd = 12 + frame.readUInt32BE(4);
  const headers = decodeHeaders(frame.subarray(12, headerEnd));
  const body = frame.subarray(headerEnd, checksumOffset);
  const messageType = headers[":message-type"];
  if (messageType?.type !== "string" || messageType.value !== "event") {
    throw new Error("cannot record a frame without :message-type=event in an event-only fixture");
  }
  const eventType = headers[":event-type"];
  if (eventType?.type !== "string") throw new Error("expected a string :event-type header");
  const payload = decodeUTF8(body);
  const singleLine = payload.replace(/[\r\n]/g, " ");
  if (singleLine !== payload) checkJSONPayload(payload);
  const line = `{${JSON.stringify(eventType.value)}:${singleLine}}`;
  checkFixtureLine(Buffer.byteLength(line));
  readFixtureLine(line);
  return line;
}

function checkJSONPayload(payload: string): void {
  let value: unknown;
  try {
    value = JSON.parse(payload);
  } catch (cause) {
    throw new Error("invalid JSON payload", { cause });
  }
  if (value === null || typeof value !== "object" || Array.isArray(value)) {
    throw new Error("expected a JSON object payload");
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

function readFixtureLine(text: string) {
  const prefix = /^[ \t\r]*\{[ \t\r]*("(?:[^"\\\u0000-\u001f]|\\.)*")[ \t\r]*:/.exec(text);
  const wrapper = text.trimEnd();
  if (!prefix || !wrapper.endsWith("}") || /[^ \t\r]/.test(text.slice(wrapper.length))) {
    throw new Error("expected an object with one event type");
  }
  const eventType: string = JSON.parse(prefix[1]);
  checkEventType(eventType);
  const payload = wrapper.slice(prefix[0].length, -1);
  checkJSONPayload(payload);
  return { eventType, payload: payload.trim() };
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
      const { eventType, payload } = readFixtureLine(decodeUTF8(bytes));
      frames.push(codec.encode({
        headers: {
          ":message-type": { type: "string", value: "event" },
          ":event-type": { type: "string", value: eventType },
          ":content-type": { type: "string", value: "application/json" },
        },
        body: encodeUTF8(payload),
      }));
    } catch (cause) {
      throw new Error(`${path}:${line}: ${cause}`, { cause });
    }
  }
  if (frames.length === 0) throw new Error(`${path}:1: empty event-stream fixture`);
  return Buffer.concat(frames);
}
