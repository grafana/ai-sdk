import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { request, type IncomingMessage } from "node:http";
import { finished } from "node:stream/promises";
import { startChatReadBackend, startChatReadIngress, type ChatReadMarkerControl, type ReadTool } from "./gateway-agent-chat-read.mts";
import { startPlatformHost } from "./gateway-platform-host.mts";

const catalogName = "agent-read";
const nativeModel = "scripted-read";

export async function startMountedChatRead({ binaries, gateway, publicModel, marker, tool, signal, wrongMarker }: {
  binaries: string; gateway: string; publicModel: string; marker: string; tool: ReadTool; signal: AbortSignal; wrongMarker?: ChatReadMarkerControl;
}) {
  signal.throwIfAborted();
  const key = `scripted-${randomUUID()}`;
  const token = `glsa_${randomUUID()}`;
  const native = await startChatReadBackend({ key, model: nativeModel, marker, tool, wrongMarker });
  let host: Awaited<ReturnType<typeof startPlatformHost>> | undefined;
  let ingress: Awaited<ReturnType<typeof startChatReadIngress>> | undefined;
  let mountStatus: number | undefined;
  const close = async () => {
    const errors: string[] = [];
    for (const [name, service] of [["ingress", ingress], ["platform host", host], ["native backend", native]] as const) {
      try { await service?.close(); }
      catch { errors.push(`${name} cleanup failed`); }
    }
    if (errors.length) throw new Error(errors.join("; "));
  };
  try {
    host = await startPlatformHost({ binaries, gateway, token, signal, customEndpoint: native.url });
    const provision = new URL(host.namespaceURL + "/modelcatalogs");
    const body = JSON.stringify({
      metadata: { name: catalogName },
      spec: {
        providers: { scripted: { type: "openai-compatible", baseURL: native.url, providerName: "scripted" } },
        models: { [publicModel]: { name: "Agent Read", primary: { provider: "scripted", model: nativeModel } } },
      },
      secure: { scripted: { create: key } },
    });
    const create = request(provision, { signal, method: "POST", agent: false, headers: {
      authorization: `Bearer ${token}`, "content-type": "application/json", "content-length": Buffer.byteLength(body),
    } });
    create.end(body);
    const [reply] = await once(create, "response") as [IncomingMessage];
    reply.resume();
    await finished(reply, { cleanup: true, signal });
    mountStatus = reply.statusCode;
    if (mountStatus !== 201) throw new Error("catalog not created");
    const mounted = await startChatReadIngress(`${host.namespaceURL}/modelcatalogs/${catalogName}/v1`, { token, model: publicModel, marker, tool, signal });
    ingress = mounted;
    return {
      baseURL: mounted.url, token, callID: native.callID, close,
      evidence: () => ({ ingress: mounted.evidence(), native: native.evidence() }),
    };
  } catch {
    const status = mountStatus === undefined || mountStatus === 201 ? "starting mounted Chat Read failed" : `mounting agent catalog returned HTTP ${mountStatus}`;
    try { await close(); }
    catch (cleanup) { throw new Error(`${status}; ${cleanup}`); }
    throw new Error(status);
  }
}
