export function replayLaneCount(value = process.env.GATEWAY_REPLAY_LANES) {
  const count = value === undefined ? 6 : Number(value);
  if (!Number.isInteger(count) || count < 1 || count > 16) throw new Error("GATEWAY_REPLAY_LANES must be an integer from 1 to 16");
  return count;
}

export async function runLanes(length: number, lanes: number, run: (index: number) => Promise<void>) {
  if (!Number.isInteger(lanes) || lanes < 1) throw new Error("expected a positive lane count");
  const workers = await Promise.allSettled(Array.from({ length: Math.min(lanes, length) }, async (_, lane) => {
    for (let index = lane; index < length; index += lanes) await run(index);
  }));
  const failure = workers.find(worker => worker.status === "rejected");
  if (failure) throw failure.reason;
}

export function replayInstance(provider: string, lane: number) {
  return lane === 0 ? provider : `${provider}-${lane}`;
}

export function bedrockLaneRegion(lane: number) {
  return `us-east-${lane + 2}`;
}

export function nativeReplayAuthority(provider: string, lane: number) {
  switch (provider) {
    case "bedrock": return `bedrock-runtime.${bedrockLaneRegion(lane)}.amazonaws.com:443`;
    case "openai": return `api.openai.com:${lane === 0 ? 443 : 4400 + lane}`;
    default: return undefined;
  }
}
