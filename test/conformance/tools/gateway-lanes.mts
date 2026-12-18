export function replayLaneCount(value = process.env.GATEWAY_REPLAY_LANES) {
  const count = value === undefined ? 6 : Number(value);
  if (!Number.isInteger(count) || count < 1 || count > 16) throw new Error("GATEWAY_REPLAY_LANES must be an integer from 1 to 16");
  return count;
}

export function balanceReplayLanes(rows: readonly { client: string }[], lanes: number) {
  const next = new Map<string, number>();
  return rows.map(({ client }) => {
    const lane = next.get(client) ?? 0;
    next.set(client, (lane + 1) % lanes);
    return lane;
  });
}

export async function runLanes(length: number, lanes: number, run: (index: number) => Promise<void>, assignments?: readonly number[]) {
  if (!Number.isInteger(lanes) || lanes < 1) throw new Error("expected a positive lane count");
  if (assignments && assignments.length !== length) throw new Error("lane assignments must cover every row");
  const indices = Array.from({ length: lanes }, () => [] as number[]);
  for (let index = 0; index < length; index++) {
    const lane = assignments ? assignments[index] : index % lanes;
    if (!indices[lane]) throw new Error(`invalid lane for row ${index}`);
    indices[lane].push(index);
  }
  const workers = await Promise.allSettled(indices.map(async lane => {
    for (const index of lane) await run(index);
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
