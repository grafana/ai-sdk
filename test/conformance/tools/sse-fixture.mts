export function sseFixtureResponse(fixture: Buffer): Buffer {
  const lines = fixture.toString("utf8").split("\n").filter(Boolean);
  return Buffer.from(lines.map(line => `event: ${eventType(line)}\ndata: ${line}\n\n`).join(""));
}

function eventType(line: string): string {
  try {
    return JSON.parse(line).type ?? "unknown";
  } catch {
    return "unknown";
  }
}
