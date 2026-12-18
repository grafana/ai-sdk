export const firstEventLine = "sdk-first-stream-event\n";

export function reportFirstEvent() {
  process.stdout.write(firstEventLine);
}
