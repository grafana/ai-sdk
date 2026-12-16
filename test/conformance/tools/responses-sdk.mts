import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { Agent } from "undici";
import type { ResponseStream } from "openai/lib/responses/ResponseStream";

export interface ResponsesDriverInput {
  baseURL: string;
  token: string;
  request: Record<string, unknown>;
}

export function verifyResponsesReferenceVersion(version: string) {
  const { VERSION } = createRequire(import.meta.url)("openai/version");
  assert.equal(VERSION, version, "installed OpenAI SDK differs from the Responses reference pin");
}

export async function withResponsesStream<T>({ baseURL, token, request }: ResponsesDriverInput, signal: AbortSignal,
  observe: (stream: ResponseStream<unknown>) => Promise<T>) {
  const loopbackError = "Responses SDK requires a loopback recording or replay endpoint";
  assert.ok(typeof baseURL === "string" && URL.canParse(baseURL) && !/[?#]/.test(baseURL), loopbackError);
  const endpoint = new URL(baseURL);
  assert.ok(endpoint.protocol === "http:" && endpoint.hostname === "127.0.0.1" && endpoint.port && !endpoint.username && !endpoint.password,
    loopbackError);
  assert.ok(typeof token === "string" && token.trim(), "Responses SDK requires a loopback credential");
  assert.ok(!process.env.OPENAI_CUSTOM_HEADERS, "Responses SDK does not accept ambient custom headers");
  const { model, stream: streaming } = request;
  assert.ok(typeof model === "string" && model.trim() && streaming === true, "Responses observer expects a streaming request and model");
  signal.throwIfAborted();

  const { default: OpenAI } = await import("openai");
  const dispatcher = new Agent();
  const path = endpoint.pathname.replace(/\/$/, "") + "/responses";
  try {
    const sdk = new OpenAI({ baseURL: endpoint.href, apiKey: token, maxRetries: 0, organization: null, project: null,
      adminAPIKey: null, webhookSecret: null, logLevel: "off",
      fetch: async (input, init) => {
        const wire = new Request(input, { ...init, redirect: "error" });
        const url = new URL(wire.url);
        assert.ok(url.origin === endpoint.origin && url.pathname === path && !url.search && wire.method === "POST", loopbackError);
        assert.ok(wire.headers.get("authorization") === `Bearer ${token}` && !wire.headers.has("x-api-key"), "unexpected Responses SDK authorization");
        assert.equal(wire.headers.get("content-type"), "application/json", "unexpected Responses SDK content type");
        const options: RequestInit & { dispatcher: Agent } = { dispatcher, headers: {
          authorization: `Bearer ${token}`, "content-type": "application/json", accept: "text/event-stream",
        } };
        const response = await fetch(wire, options);
        assert.ok(response.status === 200 && response.headers.get("content-type")?.split(";", 1)[0].trim().toLowerCase() === "text/event-stream",
          "Responses observer requires an HTTP 200 SSE stream");
        return response;
      },
    });
    const stream = sdk.responses.stream({ ...request, model, stream: true }, { signal });
    try { return await observe(stream); }
    finally { stream.abort(); }
  } finally { await dispatcher.destroy(); }
}
