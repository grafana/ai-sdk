import { readFileSync } from "node:fs";
import { captureChat, type DriverInput } from "./gateway-chat-client.mts";
import { reportFirstEvent } from "./gateway-driver-event.mts";

const input = JSON.parse(readFileSync(0, "utf8")) as DriverInput;
const controller = new AbortController();
for (const signal of ["SIGINT", "SIGTERM"] as const) process.once(signal, () => controller.abort());
console.log(JSON.stringify(await captureChat(input, controller.signal, input.reportFirstEvent ? reportFirstEvent : undefined)));
