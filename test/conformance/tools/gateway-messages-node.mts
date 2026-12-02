import { readFileSync } from "node:fs";
import Anthropic, { APIError } from "@anthropic-ai/sdk";

interface Input {
  baseURL: string;
  token: string;
  model: string;
  prompt: string;
  scenario: string;
}

function project(message: Anthropic.Message) {
  const { model, id, role, stop_reason, usage, content } = message;
  return {
    model, id, role, stopReason: stop_reason ?? "",
    usage: [usage.input_tokens, usage.output_tokens, usage.cache_read_input_tokens ?? 0, usage.cache_creation_input_tokens ?? 0],
    content: content.map(block => {
      if (block.type === "text") return { type: block.type, text: block.text };
      if (block.type === "tool_use") return { type: block.type, id: block.id, name: block.name, input: block.input };
      return { type: block.type };
    }),
  };
}

function observe(event: Anthropic.RawMessageStreamEvent) {
  if (event.type === "content_block_delta") {
    const { type, index, delta } = event;
    if (delta.type === "text_delta") return { type, index, delta: delta.text };
    if (delta.type === "input_json_delta") return { type, index, delta: delta.partial_json };
    return { type, index };
  }
  return "index" in event ? { type: event.type, index: event.index } : { type: event.type };
}

async function trace(response: Response) {
  const maxBytes = 16 * 1024;
  if (!response.body) return { error: "missing messages error stream body" };
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let text = "";
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return { text: text + decoder.decode() };
      size += value.byteLength;
      if (size > maxBytes) {
        void reader.cancel();
        return { error: "messages trace exceeds limit" };
      }
      text += decoder.decode(value, { stream: true });
    }
  } catch {
    return { error: "messages error stream trace could not reach EOF" };
  }
}

async function observeSettings(request: Request) {
  const body = await request.json() as Anthropic.MessageCreateParamsNonStreaming;
  const system = Array.isArray(body.system) ? body.system : [];
  const tools = body.tools ?? [];
  return [body.thinking?.type === "adaptive", body.cache_control?.type === "ephemeral",
    system.length === 1 && system[0].cache_control?.type === "ephemeral",
    tools.length === 1 && tools[0].cache_control?.type === "ephemeral",
    body.tool_choice?.type === "auto" && body.tool_choice.disable_parallel_tool_use === true,
    body.output_config?.effort === "high"];
}

async function run(input: Input) {
  const base = new URL(input.baseURL);
  if (base.protocol !== "http:" || base.hostname !== "127.0.0.1" || !base.port || !input.token) {
    throw new Error("messages driver requires a loopback URL and synthetic token");
  }
  const requests: { method: string; path: string; credential: string; status: number; settings?: boolean[] }[] = [];
  const turns: { message: ReturnType<typeof project>; events: ReturnType<typeof observe>[] }[] = [];
  let errorTrace: ReturnType<typeof trace> | undefined;
  let failure: { kind: string; type?: string; message?: string } | undefined;
  const signal = AbortSignal.timeout(15_000);
  const client = new Anthropic({
    baseURL: input.baseURL, authToken: input.token, maxRetries: 0, logLevel: "off",
    defaultHeaders: input.scenario === "messages-api-key-only" ? { Authorization: null, "X-Api-Key": input.token } : undefined,
    fetch: async (target, init) => {
      const request = new Request(target, { ...init, redirect: "error" });
      const auth = request.headers.get("authorization");
      const key = request.headers.get("x-api-key");
      const credential = auth === `Bearer ${input.token}` && key === null ? "bearer"
        : auth === null && key === input.token ? "x-api-key" : "unexpected";
      const settings = input.scenario.endsWith("settings") ? await observeSettings(request.clone()) : undefined;
      const response = await fetch(request);
      requests.push({ method: request.method, path: new URL(request.url).pathname, credential, status: response.status, settings });
      if (input.scenario === "messages-stream-error") errorTrace = trace(response.clone());
      return response;
    },
  });
  const params: Anthropic.MessageCreateParamsNonStreaming = {
    model: input.model, max_tokens: 128, messages: [{ role: "user", content: input.prompt }],
  };
  const tool: Anthropic.Tool = { name: "lookup", input_schema: { type: "object" } };
  function classify(error: unknown) {
    if (!(error instanceof APIError)) return { kind: "unexpected" };
    const body = error.error as { error?: { type?: string; message?: string } } | undefined;
    return { kind: "api", type: body?.error?.type, message: body?.error?.message };
  }
  async function stream() {
    const sdk = client.messages.stream(params, { signal });
    const events: ReturnType<typeof observe>[] = [];
    try {
      for await (const event of sdk) events.push(observe(event));
      const message = await sdk.finalMessage();
      turns.push({ message: project(message), events });
      return message;
    } catch (error) {
      if (sdk.currentMessage) turns.push({ message: project(sdk.currentMessage), events });
      failure = classify(error);
    }
  }
  switch (input.scenario) {
    case "messages-stream-text":
    case "messages-stream-error":
      await stream();
      break;
    case "messages-tool-continuation": {
      params.tools = [{
        ...tool, input_schema: { type: "object", properties: { city: { type: "string" } }, required: ["city"] },
      }];
      const first = await stream();
      const calls = first?.content.filter(block => block.type === "tool_use") ?? [];
      if (first?.stop_reason === "tool_use" && calls.length === 2) {
        params.messages.push(
          { role: "assistant", content: calls.map(({ id, name, input }) => ({ type: "tool_use", id, name, input })) },
          { role: "user", content: calls.map(({ id }) => ({ type: "tool_result", tool_use_id: id, content: `result for ${id}` })) },
        );
        await stream();
      }
      break;
    }
    case "messages-settings":
    case "messages-responses-settings":
      params.tools = [{ ...tool, input_schema: { type: "object", properties: {} }, cache_control: { type: "ephemeral" } }];
      params.system = [{ type: "text", text: "guide", cache_control: { type: "ephemeral" } }];
      params.cache_control = { type: "ephemeral" };
      params.thinking = { type: "adaptive" };
      params.tool_choice = { type: "auto", disable_parallel_tool_use: true };
      params.output_config = { effort: "high" };
      // Fall through to the unary SDK call.
    case "messages-unary-text":
    case "messages-api-key-only":
    case "messages-refused-image": {
      if (input.scenario === "messages-refused-image") {
        params.messages = [{ role: "user", content: [{ type: "image", source: { type: "base64", media_type: "image/png", data: "AA==" } }] }];
      }
      try {
        turns.push({ message: project(await client.messages.create(params, { signal })), events: [] });
      } catch (error) { failure = classify(error); }
      break;
    }
    default:
      throw new Error("unknown messages scenario");
  }
  const observed = await errorTrace;
  if (observed?.error) throw new Error(observed.error);
  return { completed: failure === undefined, requests, turns, failure, errorTrace: observed?.text };
}

const input = JSON.parse(readFileSync(0, "utf8")) as Input;
console.log(JSON.stringify(await run(input)));
