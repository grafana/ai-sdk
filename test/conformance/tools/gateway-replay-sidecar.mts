import { once } from "node:events";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { connect } from "node:net";
import { checkBedrockRequest, startNativeProviderProxy, type BedrockReplayCredentials } from "./gateway-native-replay.mts";
import { nativeReplayAuthority, replayInstance } from "./gateway-lanes.mts";
import { startReplayServer, type ReplayServer, type ReplaySession } from "./replay.mts";

export type ReplayCommand =
  | { operation: "start"; providers: string[]; credentials: BedrockReplayCredentials; lanes?: number; tls?: { cert: string; key: string } }
  | { operation: "activate"; provider: string; row: string; fixture: { responses: string[]; unary: boolean } }
  | { operation: "deactivate"; provider: string }
  | { operation: "finish" };

export interface ReplayPorts { host: string; providers: Record<string, number>; proxy?: number }
export interface ReplayFinish { stray: string[]; errors: string[] }

async function serve(port: number, host: string, token: string) {
  if (!token) throw new Error("replay control requires a token");
  const replays = new Map<string, ReplayServer>();
  const sessions = new Map<string, ReplaySession>();
  let native: Awaited<ReturnType<typeof startNativeProviderProxy>> | undefined;
  let started = false;

  const run = async (input: ReplayCommand) => {
    switch (input.operation) {
      case "start": {
        if (started) throw new Error("replay sidecar already started");
        started = true;
        const ports: ReplayPorts = { host, providers: {} };
        const targets: Record<string, string> = {};
        for (const provider of input.providers) {
          for (let lane = 0; lane < (input.lanes ?? 1); lane++) {
            const instance = replayInstance(provider, lane);
            const check = provider === "bedrock" ? (req: Parameters<typeof checkBedrockRequest>[0], body: Buffer) => checkBedrockRequest(req, body, input.credentials, lane) : undefined;
            const replay = await startReplayServer(provider, host, check);
            replays.set(instance, replay);
            ports.providers[instance] = Number(new URL(replay.url).port);
            const authority = nativeReplayAuthority(provider, lane);
            if (authority) targets[authority] = `http://127.0.0.1:${ports.providers[instance]}`;
          }
        }
        if (Object.keys(targets).length) {
          native = await startNativeProviderProxy(targets, { host, ...input.tls });
          ports.proxy = Number(new URL(native.url).port);
        }
        return ports;
      }
      case "activate": {
        const replay = replays.get(input.provider);
        if (!replay) throw new Error(`missing ${input.provider} replay`);
        const { unary, responses } = input.fixture;
        sessions.set(input.provider, replay.activate(input.row, { unary, responses: responses.map(response => Buffer.from(response, "base64")) }));
        return null;
      }
      case "deactivate": {
        const session = sessions.get(input.provider);
        if (!session) throw new Error(`no active ${input.provider} replay session`);
        replays.get(input.provider)!.deactivate();
        sessions.delete(input.provider);
        return session;
      }
      case "finish": {
        const errors: string[] = [];
        if (native) {
          try { await native.stop(); }
          catch (error) { errors.push(`native proxy cleanup: ${error}`); }
        }
        for (const replay of replays.values()) {
          try { await replay.close(); }
          catch (error) { errors.push(`replay cleanup: ${error}`); }
        }
        return { stray: [...replays.values()].flatMap(replay => replay.stray), errors } satisfies ReplayFinish;
      }
    }
  };

  const control = createServer({ keepAliveTimeout: 30_000 }, async (req, res) => {
    if (req.headers.authorization !== `Bearer ${token}`) {
      req.resume();
      res.writeHead(401, { Connection: "close" }).end("Unauthorized replay control request");
      return;
    }
    if (req.url !== "/" || (req.method !== "POST" && req.method !== "GET")) {
      req.resume();
      res.writeHead(405).end();
      return;
    }
    if (req.method === "GET") {
      req.resume();
      res.end("null");
      return;
    }
    try {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(chunk);
      const result = await run(JSON.parse(Buffer.concat(chunks).toString("utf8")));
      res.end(JSON.stringify(result));
    } catch (error) {
      res.writeHead(500).end(String(error));
    }
  });
  control.listen(port, "127.0.0.1");
  await once(control, "listening");
  const address = control.address();
  if (!address || typeof address === "string") throw new Error("replay control did not bind a port");
  process.stdout.write(`${address.port}\n`);
}

function tunnel(target: string, port: number) {
  const socket = connect(port, target);
  socket.on("error", error => { console.error(error.message); process.exitCode = 1; });
  socket.on("close", () => process.stdin.destroy());
  process.stdin.pipe(socket);
  socket.pipe(process.stdout, { end: false });
}

const [operation, argument, port, tokenFile] = process.argv.slice(2);
switch (operation) {
  case "serve": await serve(Number(port), argument, readFileSync(tokenFile, "utf8")); break;
  case "tunnel": tunnel(argument, Number(port)); break;
  default: throw new Error(`unknown replay sidecar operation: ${operation}`);
}
