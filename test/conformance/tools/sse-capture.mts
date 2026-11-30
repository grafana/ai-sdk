import { parseExpression } from "@babel/parser";
import { createParser } from "eventsource-parser";

const REPLAY_LINE_LIMIT = 1024 * 1024;

export function captureSSEFixture(body: Uint8Array, location: string, provider: string): string {
  let text: string;
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(body);
  } catch {
    throw new Error(`${location}: SSE capture is not valid UTF-8`);
  }
  if (text.startsWith("\uFEFF") || text.startsWith("ï»¿")) {
    throw new Error(`${location}: ambiguous initial SSE BOM`);
  }

  const lines: string[] = [];
  let ordinal = 0;
  let phase: "body" | "terminal-cr" | "probe" = "body";
  const parser = createParser({
    onEvent({ data, event }) {
      if (phase === "terminal-cr") {
        throw new Error(`${location}: terminal CR dispatches an event not seen by the pinned SDK`);
      }
      if (phase === "probe") {
        throw new Error(`${location}: incomplete SSE event at EOF`);
      }
      ordinal++;
      if (data === "[DONE]") return;

      const atEvent = `${location}: SSE event ${ordinal}`;
      const value = parseObject(data, atEvent);
      const line = data.replaceAll("\n", " ");
      if (Buffer.byteLength(line) >= REPLAY_LINE_LIMIT) {
        throw new Error(`${atEvent} exceeds the Go SSE replay line limit`);
      }
      for (const [key, type] of Object.entries(value)) {
        if (key.toLowerCase() === "type" && (typeof type !== "string" || /[\r\n]/.test(type))) {
          throw new Error(`${atEvent} has an unrepresentable replay event name`);
        }
      }
      if (provider === "anthropic" && (!event || value.type !== event || countTypeMembers(data, atEvent) !== 1)) {
        throw new Error(`${atEvent} does not match its Anthropic replay event name`);
      }
      lines.push(line);
    },
  });
  parser.feed(text);
  if (text.endsWith("\r")) {
    phase = "terminal-cr";
    parser.feed("\n");
  } else if (text !== "" && !text.endsWith("\n")) {
    throw new Error(`${location}: incomplete SSE line at EOF`);
  }
  phase = "probe";
  parser.feed("\n");
  return lines.map(line => line + "\n").join("");
}

function countTypeMembers(json: string, location: string): number {
  try {
    const object = parseExpression(json, { errorRecovery: true });
    if (object.type === "ObjectExpression") {
      return object.properties.filter(prop => prop.type === "ObjectProperty" &&
        prop.key.type === "StringLiteral" && prop.key.value.toLowerCase() === "type").length;
    }
  } catch {
    throw new Error(`${location} cannot be checked for an ambiguous Anthropic replay event name`);
  }
  throw new Error(`${location} cannot be checked for an ambiguous Anthropic replay event name`);
}

function parseObject(data: string, location: string): Record<string, unknown> {
  let value: unknown;
  try {
    value = JSON.parse(data);
  } catch {
    throw new Error(`${location} is not a JSON object`);
  }
  if (value === null || typeof value !== "object" || Array.isArray(value)) {
    throw new Error(`${location} is not a JSON object`);
  }
  return value as Record<string, unknown>;
}
