import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { createHash, createHmac } from "node:crypto";
import { once } from "node:events";
import { crc32 } from "node:zlib";
import { setTimeout as delay } from "node:timers/promises";

export const bedrockAuthority = "bedrock-runtime.us-east-2.amazonaws.com:443";
export const bedrockControlAuthority = "bedrock.us-east-2.amazonaws.com:443";
export const bedrockFoundation = "amazon.nova-lite-v1:0";
export const bedrockFoundationARN = `arn:aws:bedrock:us-east-2::foundation-model/${bedrockFoundation}`;
export const bedrockListedProfileID = "us.anthropic.claude-sonnet-4-6";
export const bedrockProfile = "arn:aws:bedrock:us-east-2:123456789012:inference-profile/us.anthropic.claude-sonnet-4-6";
export const bedrockSignature = "synthetic-reasoning-signature";
export const bedrockThought = "  synthetic reasoning  ";
export const bedrockTestCredentials = {
  AWS_ACCESS_KEY_ID: "DUMMYBEDROCKACCESS",
  AWS_SECRET_ACCESS_KEY: "dummy-bedrock-secret",
  AWS_SESSION_TOKEN: "dummy-bedrock-session",
  AWS_BEARER_TOKEN_BEDROCK: "dummy-ambient-bearer",
  AWS_REGION: "us-west-2",
  AWS_EC2_METADATA_DISABLED: "true",
  AWS_PROFILE: "",
  AWS_DEFAULT_PROFILE: "",
  AWS_ENDPOINT_URL: "https://bedrock-endpoint-ignored.invalid",
  AWS_ENDPOINT_URL_BEDROCK_RUNTIME: "https://bedrock-runtime-endpoint-ignored.invalid",
};

type FakeBedrockRequest = {
  path: string;
  body: Record<string, any>;
  bodyBytes: Buffer;
  headers: IncomingMessage["headers"];
};

export function verifiesConverseSignature(call: Pick<FakeBedrockRequest, "path" | "headers" | "bodyBytes">, secret: string, expectedRegion = "us-east-2"): boolean {
  const auth = /^AWS4-HMAC-SHA256 Credential=[^/]+\/(\d{8})\/([a-z0-9-]+)\/bedrock\/aws4_request, SignedHeaders=([a-z0-9;-]+), Signature=([0-9a-f]{64})$/.exec(call.headers.authorization ?? "");
  const date = call.headers["x-amz-date"];
  if (!auth || auth[2] !== expectedRegion || typeof date !== "string" || !date.startsWith(auth[1])) return false;
  const [, day, region, signedHeaders, signature] = auth;
  const scope = `${day}/${region}/bedrock/aws4_request`;
  const headerNames = signedHeaders.split(";");
  if (headerNames.some(name => call.headers[name] === undefined)) return false;
  const canonicalHeaders = headerNames.map(name => {
    const value = call.headers[name]!;
    return `${name}:${(Array.isArray(value) ? value : [value]).map(v => v.trim().replace(/\s+/g, " ")).join(",")}\n`;
  }).join("");
  const sha256 = (value: string | Buffer) => createHash("sha256").update(value).digest("hex");
  const mac = (key: Buffer, value: string) => createHmac("sha256", key).update(value).digest();
  const canonical = ["POST", call.path.replaceAll("%", "%25"), "", canonicalHeaders, signedHeaders, sha256(call.bodyBytes)].join("\n");
  const key = [day, region, "bedrock", "aws4_request"].reduce(mac, Buffer.from(`AWS4${secret}`));
  return mac(key, ["AWS4-HMAC-SHA256", date, scope, sha256(canonical)].join("\n")).toString("hex") === signature;
}

function frame(type: string, value: object | string, exception = false) {
  const header = (key: string, text: string) => {
    const name = Buffer.from(key);
    const data = Buffer.from(text);
    const length = Buffer.alloc(3);
    length.writeUInt8(7);
    length.writeUInt16BE(data.length, 1);
    return Buffer.concat([Buffer.from([name.length]), name, length, data]);
  };
  const headers = Buffer.concat([
    header(":message-type", exception ? "exception" : "event"),
    header(exception ? ":exception-type" : ":event-type", type),
    header(":content-type", "application/json"),
  ]);
  const payload = Buffer.from(typeof value === "string" ? value : JSON.stringify(value));
  const prelude = Buffer.alloc(12);
  prelude.writeUInt32BE(prelude.length + headers.length + payload.length + 4);
  prelude.writeUInt32BE(headers.length, 4);
  prelude.writeUInt32BE(crc32(prelude.subarray(0, 8)), 8);
  const body = Buffer.concat([prelude, headers, payload]);
  const checksum = Buffer.alloc(4);
  checksum.writeUInt32BE(crc32(body));
  return Buffer.concat([body, checksum]);
}

export async function startBedrock() {
  const requests: FakeBedrockRequest[] = [];
  const listings: Array<Pick<FakeBedrockRequest, 'path' | 'headers'>> = [];
  const state = {
    scenario: "success",
    release: undefined as (() => void) | undefined,
    canceled: false,
    byokFailures: new Map<string, { status: number; secret: string }>(),
    echoCredentials: undefined as { accessKeyId: string; secretAccessKey: string; sessionToken?: string } | undefined,
  };
  const usage = { inputTokens: 8, outputTokens: 4, totalTokens: 12, cacheReadInputTokens: 2 };
  const server = createServer(async (request, response) => {
    try {
      if (request.method === "GET") {
        listings.push({ path: request.url ?? "", headers: request.headers });
        await list(request, response);
        return;
      }
      const chunks: Buffer[] = [];
      for await (const chunk of request) chunks.push(chunk as Buffer);
      const bodyBytes = Buffer.concat(chunks);
      const body = JSON.parse(bodyBytes.toString());
      const path = request.url ?? "";
      requests.push({ path, body, bodyBytes, headers: request.headers });
      await reply(response, path.endsWith("/converse-stream"), body, request.headers);
    } catch (error) {
      response.destroy(error as Error);
    }
  });
  async function list(request: IncomingMessage, response: ServerResponse) {
    const auth = request.headers.authorization ?? "";
    const url = new URL(request.url ?? "/", "http://fixture.invalid");
    const signed = /^AWS4-HMAC-SHA256 Credential=([^/]+)\/\d{8}\/us-east-2\/bedrock\/aws4_request,/.exec(auth);
    const access = signed?.[1] ?? "";
    const send = (code: number, body: object) => response.writeHead(code, { "content-type": "application/json" }).end(JSON.stringify(body));
    if (!access || access.includes("-denied-") || (access.includes("-partial-") && url.pathname === "/inference-profiles")) {
      send(403, { message: "bedrock-test-private-denial" });
      return;
    }
    if (access.includes("-delayed-") && url.pathname === "/foundation-models") await delay(300);
    if (url.pathname === "/foundation-models" && url.search === "?byOutputModality=TEXT") {
      send(200, { modelSummaries: [{ modelId: bedrockFoundation, modelArn: bedrockFoundationARN }] });
    } else if (url.pathname === "/inference-profiles" && url.search === "?maxResults=100") {
      send(200, { inferenceProfileSummaries: [], nextToken: "A+/=%" });
    } else if (url.pathname === "/inference-profiles" && url.search === "?maxResults=100&nextToken=A%2B%2F%3D%25") {
      send(200, { inferenceProfileSummaries: [{ inferenceProfileId: bedrockListedProfileID, inferenceProfileArn: bedrockProfile }], nextToken: null });
    } else {
      send(400, { message: "unexpected list operation" });
    }
  }
  async function reply(response: ServerResponse, stream: boolean, body: FakeBedrockRequest["body"], headers: IncomingMessage["headers"]) {
    const scenario = state.scenario;
    const options = {
      "x-amzn-requestid": "bedrock-native-id",
      "content-type": stream ? "application/vnd.amazon.eventstream" : "application/json",
    };
    if (scenario === "cancel-setup") {
      await hold(response);
      return;
    }
    const auth = String(headers.authorization);
    const signature = auth.split("Signature=")[1] ?? "";
    const accessKeyId = auth.match(/Credential=([^/]+)\//)?.[1] ?? "";
    const byokFailure = state.byokFailures.get(accessKeyId);
    if (byokFailure && scenario !== "byok-late") {
      response.writeHead(byokFailure.status, options).end(JSON.stringify({
        message: `Bedrock capacity is busy: ${accessKeyId} ${byokFailure.secret} ${signature}`,
        code: "capacity",
      }));
      return;
    }
    const echo = state.echoCredentials ?? {
      accessKeyId: bedrockTestCredentials.AWS_ACCESS_KEY_ID,
      secretAccessKey: bedrockTestCredentials.AWS_SECRET_ACCESS_KEY,
      sessionToken: bedrockTestCredentials.AWS_SESSION_TOKEN,
    };
    const text = scenario === "byok-late" && byokFailure
      ? `Capacity is busy: ${accessKeyId} ${byokFailure.secret} ${signature}`
      : scenario === "echo" ? "Capacity is busy: " + [echo.accessKeyId, echo.secretAccessKey, echo.sessionToken, signature].join(" ")
      : "Capacity is busy";
    const failure = { message: text, type: "ServiceUnavailableException", code: "capacity" };
    if (scenario === "early" || (scenario === "early-first" && auth.includes("Credential=saved-access-primary/"))) {
      response.writeHead(503, options).end(JSON.stringify(failure));
      return;
    }
    if (scenario === "incomplete-error") {
      response.writeHead(400, options).end(JSON.stringify({
        message: "incomplete-native-prose", type: "ThrottlingException", code: "incomplete-native-code",
      }) + " ".repeat(16 << 20));
      return;
    }
    if (scenario === "auth-error") {
      const detail = { message: "private-auth-source" };
      if (stream) response.writeHead(200, options).end(frame("InvalidSignatureException", detail, true));
      else response.writeHead(403, options).end(JSON.stringify({ ...detail, __type: "aws.bedrock#InvalidSignatureException" }));
      return;
    }
    if (scenario === "expired-saved-session") {
      response.writeHead(403, options).end(JSON.stringify({ message: `${echo.accessKeyId} ${echo.sessionToken}`, __type: "aws.bedrock#ExpiredTokenException" }));
      return;
    }
    if (scenario === "helpful" || scenario === "echo" || scenario === "ordinary-exception") {
      if (!stream) {
        response.writeHead(503, { ...options, "x-amz-security-token": echo.sessionToken ?? "" }).end(JSON.stringify(failure));
      } else {
        const diagnostic = scenario === "echo"
          ? JSON.stringify({ ...failure, nested: { "X-Amz-Security-Token": "other-private-header", value: echo.sessionToken } })
            .replaceAll("dummy-bedrock-session", String.raw`\u0064ummy-bedrock-session`)
          : scenario === "ordinary-exception" ? { ...failure, type: "InvalidSignatureException" } : failure;
        response.writeHead(200, options).end(frame("serviceUnavailableException", diagnostic, true));
      }
      return;
    }
    const reasoning = scenario === "reasoning";
    const tool = scenario === "tool" || scenario === "tool-then-fail";
    const toolName = body.toolConfig?.tools?.[0]?.toolSpec?.name ?? "weather";
    if (!stream) {
      const content = tool ? [{ toolUse: { toolUseId: "bedrock-tool-1", name: toolName, input: { city: "Oslo" } } }] : [{ text: "bedrock ok" }];
      if (reasoning) content.unshift({ reasoningContent: { reasoningText: { text: bedrockThought, signature: bedrockSignature } } } as any);
      response.writeHead(200, options).end(JSON.stringify({ output: { message: { role: "assistant", content } }, stopReason: tool ? "tool_use" : "end_turn", usage, additionalModelResponseFields: { delta: { stop_sequence: "synthetic-stop" } } }));
      return;
    }
    response.writeHead(200, options);
    const event = (name: string, data: object) => response.write(frame(name, data));
    const delta = (contentBlockIndex: number, data: object) => event("contentBlockDelta", { contentBlockIndex, delta: data });
    const end = (contentBlockIndex: number) => event("contentBlockStop", { contentBlockIndex });
    event("messageStart", { role: "assistant" });
    let index = 0;
    if (reasoning) {
      delta(index, { reasoningContent: { text: bedrockThought } });
      delta(index, { reasoningContent: { signature: bedrockSignature } });
      end(index++);
    }
    if (tool) {
      event("contentBlockStart", { contentBlockIndex: index, start: { toolUse: { toolUseId: "bedrock-tool-1", name: toolName } } });
      delta(index, { toolUse: { input: '{"city":"Oslo"}' } });
    } else {
      delta(index, { text: scenario === "ordinary-raw" ? String(headers["x-amz-date"]) : "bedrock ok" });
    }
    if (scenario === "cut-open" || scenario === "cut-frame") {
      response.end(scenario === "cut-frame" ? frame("messageStop", { stopReason: "end_turn" }).subarray(0, 8) : undefined);
      return;
    }
    if (scenario === "hold" || scenario === "cancel") {
      await hold(response);
      if (response.destroyed) return;
    }
    if (scenario === "oversized-frame") {
      const prelude = Buffer.alloc(12);
      prelude.writeUInt32BE((16 << 20) + 1);
      prelude.writeUInt32BE(crc32(prelude.subarray(0, 8)), 8);
      response.end(prelude);
      return;
    }
    if (scenario === "long") {
      const payload = "z".repeat(1 << 20);
      for (let i = 0; i < 17; i++) {
        if (!delta(index, { text: payload })) {
          await once(response, "drain");
        }
      }
    }
    end(index);
    if (scenario === "cut-closed") {
      response.end();
      return;
    }
    if (scenario === "late" || scenario === "byok-late" || scenario === "tool-then-fail") {
      response.end(frame("modelStreamErrorException", failure, true));
      return;
    }
    event("messageStop", { stopReason: tool ? "tool_use" : "end_turn" });
    event("metadata", {
      usage, metrics: { latencyMs: 12 },
      ...(scenario === "ordinary-raw" ? { application: { type: "InvalidSignatureException", date: headers["x-amz-date"] } } : {}),
    });
    response.end();
  }
  async function hold(response: ServerResponse) {
    await new Promise<void>(resolve => {
      state.release = resolve;
      response.once("close", () => {
        if (!response.writableEnded) state.canceled = true;
        resolve();
      });
    });
    state.release = undefined;
  }
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (address == null || typeof address === "string") throw new Error("Bedrock fake did not bind TCP");
  return {
    url: `http://127.0.0.1:${address.port}`,
    requests,
    listings,
    state,
    async stop() {
      state.release?.();
      server.closeAllConnections();
      await new Promise<void>(resolve => server.close(() => resolve()));
    },
  };
}
