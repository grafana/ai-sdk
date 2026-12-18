import { createServer, request } from "node:http";
import { connect } from "node:net";
import { existsSync } from "node:fs";
import { setTimeout as delay } from "node:timers/promises";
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

const controlSocket = "/tmp/gateway-conformance-replay.sock";
function serve(socketPath: string, host: string) {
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

  const control = createServer(async (req, res) => {
    try {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(chunk);
      const result = await run(JSON.parse(Buffer.concat(chunks).toString("utf8")));
      res.end(JSON.stringify(result));
    } catch (error) {
      res.writeHead(500).end(String(error));
    }
  });
  control.listen(socketPath);
}

async function send(socketPath: string) {
  for (let i = 0; i < 100 && !existsSync(socketPath); i++) await delay(50);
  await new Promise<void>((resolve, reject) => {
    const req = request({ socketPath, method: "POST", path: "/" }, res => {
      res.on("error", reject);
      if (res.statusCode === 200) res.pipe(process.stdout, { end: false });
      else {
        process.exitCode = 1;
        res.pipe(process.stderr, { end: false });
      }
      res.on("end", resolve);
    });
    req.on("error", reject);
    process.stdin.pipe(req);
  });
}

function tunnel(target: string, port: number) {
  const socket = connect(port, target);
  socket.on("error", error => { console.error(error.message); process.exitCode = 1; });
  socket.on("close", () => process.stdin.destroy());
  process.stdin.pipe(socket);
  socket.pipe(process.stdout, { end: false });
}

const [operation, argument, port] = process.argv.slice(2);
switch (operation) {
  case "serve": serve(port ?? controlSocket, argument ?? "127.0.0.1"); break;
  case "send": await send(argument ?? controlSocket); break;
  case "tunnel": tunnel(argument, Number(port)); break;
  default: throw new Error(`unknown replay sidecar operation: ${operation}`);
}
