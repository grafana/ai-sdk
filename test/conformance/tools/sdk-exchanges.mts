export async function runSDKExchanges<Capture>(count: number, request: Record<string, unknown>,
  invoke: (request: Record<string, unknown>) => Promise<Capture>,
  continueRequest: (request: Record<string, unknown>, capture: Capture, remaining: number) => Record<string, unknown> | undefined,
) {
  const captures: Capture[] = [];
  for (let index = 0; index < count; index++) {
    const capture = await invoke(request);
    captures.push(capture);
    const next = continueRequest(request, capture, count - index - 1);
    if (!next) break;
    request = next;
  }
  return count === 1 ? captures[0] : captures;
}
