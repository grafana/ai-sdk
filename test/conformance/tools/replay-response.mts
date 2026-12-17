import { validateHeaderName, validateHeaderValue, type ServerResponse } from "node:http";

export interface ReplayHTTP {
  status?: number;
  headers?: Record<string, string>;
}

const allowedHeaders = new Set([
  "content-type", "retry-after", "request-id", "x-request-id", "x-amz-request-id", "x-amzn-requestid", "x-amzn-request-id", "x-amzn-errortype",
]);

export function replayHeaderAllowed(name: string) {
  return allowedHeaders.has(name) || /^(?:(?:x-|anthropic-)?ratelimit|x-rate-limit)(?:-|$)/.test(name);
}

export function replayHTTPResponse(http: ReplayHTTP | null | undefined, unary: boolean, framing: "bedrock" | "sse", bodyLength: number) {
  const status = http?.status ?? 200;
  if (!Number.isInteger(status) || status < 200 || status > 599) throw new Error("invalid replay HTTP status");
  const bodyless = status === 204 || status === 205 || status === 304;
  if (bodyless && bodyLength) throw new Error(`replay HTTP ${status} cannot carry a response body`);
  const stream = !unary && !bodyless && status < 300;
  const headers: Record<string, string> = {
    "content-type": !stream ? "application/json" : framing === "bedrock" ? "application/vnd.amazon.eventstream" : "text/event-stream",
    "cache-control": "no-cache",
  };
  for (const [name, value] of Object.entries(http?.headers ?? {})) {
    const key = name.toLowerCase();
    if (!replayHeaderAllowed(key)) continue;
    validateHeaderName(key);
    validateHeaderValue(key, value);
    headers[key] = value;
  }
  return { status, headers, stream };
}

function sseFrames(body: Buffer) {
  const frames: { bytes: Buffer; data: boolean }[] = [];
  let start = 0;
  let data = false;
  for (const line of body.toString("latin1").matchAll(/([^\r\n]*)(?:\r\n|\r|\n)/g)) {
    const field = line.index === 0 ? line[1].replace(/^\xef\xbb\xbf/, "") : line[1];
    const end = line.index + line[0].length;
    if (field === "") {
      frames.push({ bytes: body.subarray(start, end), data });
      start = end;
      data = false;
    } else if (/^data(?::|$)/.test(field)) data = true;
  }
  if (start < body.length) frames.push({ bytes: body.subarray(start), data: false });
  return frames;
}

export function writeHeldSSE(res: ServerResponse, body: Buffer, hold: (resume: () => void) => void) {
  const frames = sseFrames(body);
  const firstEvent = frames.findIndex(frame => frame.data);
  if (firstEvent < 0) return false;
  for (let i = 0; i <= firstEvent; i++) res.write(frames[i].bytes);
  hold(() => {
    for (let i = firstEvent + 1; i < frames.length; i++) res.write(frames[i].bytes);
    res.end();
  });
  return true;
}
