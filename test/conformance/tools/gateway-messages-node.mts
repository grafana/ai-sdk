import { readFileSync } from "node:fs";
import { captureMessages, type MessagesDriverInput } from "./gateway-messages-client.mts";
import { reportFirstEvent } from "./gateway-driver-event.mts";

try {
  const input = JSON.parse(readFileSync(0, "utf8")) as MessagesDriverInput;
  console.log(JSON.stringify(await captureMessages(input, new AbortController().signal, input.reportFirstEvent ? reportFirstEvent : undefined)));
} catch {
  console.error("Messages SDK driver failed input or transport setup validation");
  process.exitCode = 1;
}
