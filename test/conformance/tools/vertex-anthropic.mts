import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Socket } from "node:net";
import type { LanguageModelV4CallOptions } from "@ai-sdk/provider";
import { createGoogleVertexAnthropic } from "@ai-sdk/google-vertex/anthropic";

const input: {
  project: string;
  location: string;
  model: string;
  options: LanguageModelV4CallOptions;
  stream: boolean;
  response: string;
} = JSON.parse(readFileSync(0, "utf8"));

const token = "offline-vertex-ts-token";
let tokenCalls = 0;
const requests: ReturnType<typeof captureRequest>[] = [];
function refuseNetwork(): never {
  throw new Error("network disabled in Vertex conformance");
}
globalThis.fetch = refuseNetwork;
Socket.prototype.connect = refuseNetwork;

function captureRequest(request: Request, body: unknown) {
  const target = new URL(request.url);
  const auth = request.headers.get("authorization");
  return {
    method: request.method,
    origin: target.origin,
    path: target.pathname,
    query: target.search || (target.href.endsWith("?") ? "?" : ""),
    auth: auth === `Bearer ${token}` ? "bearer" : auth === null ? "absent" : "unexpected",
    apiKey: request.headers.has("x-api-key") || request.headers.has("x-goog-api-key"),
    versionHeader: request.headers.has("anthropic-version"),
    beta: request.headers.get("anthropic-beta") ?? "",
    contentType: request.headers.get("content-type"),
    body,
  };
}
const model = createGoogleVertexAnthropic({
  project: input.project,
  location: input.location,
  generateAuthToken: async () => {
    tokenCalls++;
    return token;
  },
  fetch: async (url, init) => {
    const request = new Request(url, init);
    requests.push(captureRequest(request, await request.json()));
    return new Response(Buffer.from(input.response, "base64"), {
      headers: { "content-type": input.stream ? "text/event-stream" : "application/json" },
    });
  },
})(input.model);

let output;
let providerMetadata;
if (input.stream) {
  const result = await model.doStream(input.options);
  const parts = [];
  for await (const part of result.stream) parts.push(part);
  output = parts;
} else {
  const result = await model.doGenerate(input.options);
  const { content, finishReason, usage, warnings } = result;
  providerMetadata = result.providerMetadata;
  output = { content, finishReason, usage, warnings };
}
assert.equal(tokenCalls, 1, "Vertex must use the fixture bearer token generator");
assert.equal(requests.length, 1, "Vertex must make exactly one inference request");
console.log(JSON.stringify({ request: requests[0], output, providerMetadata }));
