import { join } from "node:path";
import type { Result } from "./gateway-conformance-report.mts";
import type { DriverInput } from "./gateway-inbound-scenarios.mts";
import { continueMessagesRequest } from "./gateway-messages-continuation.mts";
import { command } from "./gateway-runtime.mts";

export type InboundDriver = "openai-go" | "openai-node" | "anthropic-go" | "anthropic-node";

export function isMessagesDriver(driver: InboundDriver) {
  return driver === "anthropic-go" || driver === "anthropic-node";
}

export async function captureInboundDriver(
  row: Pick<Result, "invoked" | "outcome">,
  file: string, args: string[], options?: Parameters<typeof command>[2],
) {
  const raw = await command(file, args, { ...options, onSpawn: () => {
    row.invoked = true;
    row.outcome = "failed";
  } });
  return JSON.parse(raw) as unknown;
}

export interface InboundExchange extends Pick<Result, "invoked" | "outcome"> {
  capture?: unknown;
}

export async function runInboundExchanges({ driver, driverFile, tools, signal, input, requests, exchanges }: {
  driver: InboundDriver; driverFile?: string; tools: string; signal: AbortSignal; input: DriverInput;
  requests: readonly Record<string, unknown>[]; exchanges: InboundExchange[];
}) {
  const messages = isMessagesDriver(driver);
  if (!requests.length || (!messages && requests.length !== 1)) throw new Error("unsupported fixture exchange count");
  let { request } = input;
  for (const [index, recorded] of requests.entries()) {
    if (index > 0) request = continueMessagesRequest(request, exchanges[index - 1].capture, recorded);
    const exchange: InboundExchange = { invoked: false, outcome: "not-executed" };
    exchanges.push(exchange);
    const options = { cwd: tools, signal, timeout: 20_000, input: { ...input, request } };
    if (driver === "anthropic-go" || driver === "openai-go") {
      if (!driverFile) throw new Error("Go SDK driver is not built");
      exchange.capture = await captureInboundDriver(exchange, driverFile, messages ? ["messages"] : [], options);
    } else {
      const script = messages ? "gateway-messages-node.mts" : "gateway-chat-node.mts";
      exchange.capture = await captureInboundDriver(exchange, process.execPath, ["--import", "tsx", join(tools, script)], options);
    }
    if (!exchange.capture || typeof exchange.capture !== "object" || !("completed" in exchange.capture) || exchange.capture.completed !== true) {
      throw new Error(`SDK did not complete exchange ${index + 1}`);
    }
    exchange.outcome = "passed";
  }
}
