import { readFileSync } from "node:fs";
import Anthropic, { APIError } from "@anthropic-ai/sdk";

interface Input {
  baseURL: string;
  token: string;
  request: Anthropic.MessageCreateParams;
}

function project(message: Anthropic.Message) {
  const { model, id, role, stop_reason, stop_sequence, usage, content } = message;
  return {
    model, id, role, stopReason: stop_reason ?? "", stopSequence: stop_sequence ?? null,
    usage: [usage.input_tokens, usage.output_tokens, usage.cache_read_input_tokens ?? 0, usage.cache_creation_input_tokens ?? 0],
    content: content.map(block => {
      if (block.type === "text") return { type: block.type, ...(block.text && { text: block.text }) };
      if (block.type === "tool_use") return { type: block.type, id: block.id, name: block.name, input: block.input };
      return { type: block.type };
    }),
  };
}

function observe(event: Anthropic.RawMessageStreamEvent) {
  if (event.type === "content_block_delta") {
    const { type, index, delta } = event;
    if (delta.type === "text_delta" && delta.text) return { type, index, delta: delta.text };
    if (delta.type === "input_json_delta" && delta.partial_json) return { type, index, delta: delta.partial_json };
    return { type, index };
  }
  return "index" in event ? { type: event.type, index: event.index } : { type: event.type };
}

function classify(error: unknown) {
  if (!(error instanceof APIError)) return { kind: "unexpected" };
  const body = error.error as { error?: { type?: string; message?: string } } | undefined;
  return { kind: "api", type: body?.error?.type, message: body?.error?.message };
}

async function run(input: Input) {
  const base = new URL(input.baseURL);
  if (base.protocol !== "http:" || base.hostname !== "127.0.0.1" || !base.port || !input.token) {
    throw new Error("messages driver requires a loopback URL and synthetic token");
  }
  if (!input.request.model || input.request.max_tokens <= 0) {
    throw new Error("fixture Messages request requires model and max_tokens");
  }
  const requests: { method: string; path: string; credential: string; status: number; model: string }[] = [];
  const client = new Anthropic({
    baseURL: input.baseURL, authToken: input.token, maxRetries: 0, logLevel: "off",
    fetch: async (target, init) => {
      const request = new Request(target, { ...init, redirect: "error" });
      const credential = request.headers.get("authorization") === `Bearer ${input.token}` && !request.headers.has("x-api-key")
        ? "bearer" : "unexpected";
      const body = await request.clone().json() as { model: string };
      const response = await fetch(request);
      requests.push({ method: request.method, path: new URL(request.url).pathname, credential, status: response.status, model: body.model });
      return response;
    },
  });
  const signal = AbortSignal.timeout(15_000);
  const events: ReturnType<typeof observe>[] = [];
  if (!input.request.stream) {
    try {
      const message = await client.messages.create(input.request, { signal });
      return { completed: true, requests, message: project(message), events };
    } catch (error) {
      return { completed: false, requests, events, error: classify(error) };
    }
  }
  const sdk = client.messages.stream(input.request, { signal });
  try {
    for await (const event of sdk) events.push(observe(event));
    const message = await sdk.finalMessage();
    return { completed: events.filter(event => event.type === "message_stop").length === 1, requests, message: project(message), events };
  } catch (error) {
    return { completed: false, requests, message: sdk.currentMessage && project(sdk.currentMessage), events, error: classify(error) };
  }
}

const input = JSON.parse(readFileSync(0, "utf8")) as Input;
console.log(JSON.stringify(await run(input)));
