import { readFileSync } from "node:fs";
import { captureMessages, type MessagesDriverInput } from "./gateway-messages-client.mts";

try {
  const input = JSON.parse(readFileSync(0, "utf8")) as MessagesDriverInput;
  console.log(JSON.stringify(await captureMessages(input, new AbortController().signal)));
} catch {
  console.error("Messages SDK driver failed input or transport setup validation");
  process.exitCode = 1;
}
