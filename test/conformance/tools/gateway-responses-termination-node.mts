import assert from "node:assert/strict";
import OpenAI from "openai";
import type { Agent } from "undici";
import type { DriverInput } from "./gateway-chat-client.mts";
import { officialResponseLimit } from "./official-profile.mts";

export type TerminationMode = "observe" | "cancel";

function wireBuffer(response: Response) {
  const chunks: Uint8Array[] = [];
  let size = 0;
  return {
    append(chunk: Uint8Array) {
      size += chunk.byteLength;
      assert.ok(size <= officialResponseLimit, "Responses wire exceeded capture limit");
      chunks.push(chunk);
    },
    snapshot(wireEnd: "eof" | "interrupted") {
      return {
        status: response.status, media: response.headers.get("content-type"), wireEnd,
        wire: new TextDecoder("utf-8", { fatal: true }).decode(Buffer.concat(chunks, size)),
      };
    },
  };
}

async function readWire(response: Response) {
  assert.ok(response.body, "Responses body missing");
  const reader = response.body.getReader();
  const wire = wireBuffer(response);
  try {
    for (;;) {
      const result = await reader.read().catch(() => null);
      if (!result) return wire.snapshot("interrupted");
      if (result.done) return wire.snapshot("eof");
      wire.append(result.value);
    }
  } finally {
    void reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

function captureBeforeDelivery(response: Response, watchdog: AbortSignal) {
  assert.ok(response.body, "Responses body missing");
  const wire = wireBuffer(response);
  const tap = new TransformStream<Uint8Array, Uint8Array>({
    transform(chunk, controller) {
      wire.append(chunk);
      controller.enqueue(chunk);
    },
  });
  const ended = response.body.pipeTo(tap.writable).then(() => "eof" as const, () => "interrupted" as const);
  return {
    response: new Response(tap.readable, response),
    async snapshot() {
      watchdog.throwIfAborted();
      const stop = Promise.withResolvers<never>();
      const onAbort = () => stop.reject(watchdog.reason);
      watchdog.addEventListener("abort", onAbort, { once: true });
      try {
        const end = await Promise.race([ended, stop.promise]);
        watchdog.throwIfAborted();
        return wire.snapshot(end);
      } finally {
        watchdog.removeEventListener("abort", onAbort);
      }
    },
  };
}

export async function captureResponsesTermination({ baseURL, token, request }: DriverInput, dispatcher: Agent, mode: TerminationMode, watchdog = AbortSignal.timeout(15_000)) {
  assert.ok(mode === "observe" || mode === "cancel", "unknown Responses termination mode");
  const controller = new AbortController();
  let wire: (() => ReturnType<typeof readWire>) | undefined;
  const client = new OpenAI({
    baseURL, apiKey: token, organization: null, project: null, maxRetries: 0, timeout: 15_000,
    fetch: async (input, init) => {
      const options = { ...init, dispatcher, redirect: "error" as const };
      const response = await fetch(input, options);
      assert.equal(wire, undefined, "unexpected second Responses HTTP exchange");
      if (mode === "cancel" && response.ok) {
        const tapped = captureBeforeDelivery(response, watchdog);
        wire = tapped.snapshot;
        return tapped.response;
      }
      const clone = readWire(response.clone());
      void clone.catch(error => controller.abort(error));
      wire = () => clone;
      return response;
    },
  });
  const signal = AbortSignal.any([controller.signal, watchdog]);
  const stream = client.responses.stream(request as unknown as Parameters<typeof client.responses.stream>[0], { signal });
  const events: unknown[] = [];
  let abortTriggered = false;
  stream.on("event", event => events.push(event));
  stream.on("response.output_text.delta", () => {
    if (mode !== "cancel" || abortTriggered || signal.aborted) return;
    abortTriggered = true;
    controller.abort();
  });
  const sdk = await stream.finalResponse().then(
    final => ({ kind: "resolved", status: final.status, text: final.output_text, error: final.error, incomplete: final.incomplete_details }),
    (error: unknown) => {
      if (error instanceof OpenAI.APIUserAbortError && abortTriggered) return { kind: "aborted" };
      if (error instanceof OpenAI.APIError && error.status !== undefined) {
        const body = error.error as { message?: string } | undefined;
        return { kind: "http-error", status: error.status, code: error.code, message: body?.message };
      }
      if (error instanceof OpenAI.APIError && error.code) return { kind: "stream-error", code: error.code };
      // SDK event streams can wrap an Undici body-read error in OpenAIError.
      if (error instanceof Error && error.message === "terminated") return { kind: "transport-error" };
      throw error;
    },
  );
  assert.ok(wire, "Responses SDK did not receive an HTTP response");
  return { ...await wire(), sdk, events, abortTriggered };
}
