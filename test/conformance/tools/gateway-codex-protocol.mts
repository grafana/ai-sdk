import type { CodexWorkspace } from "./gateway-codex-workspace.mts";

export const publicModel = "gateway-codex-proof";
export const nativeModel = "scripted-codex-proof";
export const publicPath = "/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-1/v1/responses";
export const nativePath = "/v1/responses";
export const codexLimits = { durationMs: 30_000, readEditPosts: 3, interruptPosts: 1, nativePerPost: 1,
  bodyBytes: 256 * 1024, eventsPerStream: 128, retries: 0, interruptQuietMs: 1_000, routeDeadlineMs: 10_000 } as const;
export const readTool = "read_marker";
export const editTool = "edit_marker";
export const editReceipt = "marker edited";
export const interruptText = "gateway-codex-hold";
export const readEditPrompt = "Read and edit the designated marker using the provided tools.";
export const interruptPrompt = "Reply with a short line of text.";

interface Exchange {
  request: { url: string; method: string; credentialRole: "caller" | "native" | "other"; body: string };
  response: { status: number; mediaType: string; events: readonly string[] };
}

export interface CodexTurn {
  id: string;
  taskID: string;
  publicCompletedAt?: number;
  public: Exchange;
  native: readonly Exchange[];
}

export interface ReadEditTask {
  taskID: string;
  startedAt: number;
  completion?: { taskID: string; type: "turn.completed" | "turn.failed"; at: number };
  reap: { taskID: string; at: number; exitCode: number | null };
}

export interface InterruptTask {
  taskID: string;
  startedAt: number;
  public: { turnID: string; acceptedAt: number; deltaAt: number };
  interrupt: { taskID: string; at: number; signal: string; delivered: boolean };
  native: { turnID: string; acceptedAt: number; heldAt: number; disconnectedAt: number; releasedAt: number;
    disposition: "peer-closed" | "deadline" | "released" };
  reap: { taskID: string; at: number; disposition: "interrupt-acknowledged" | "deadline" | "crash" | "completed" };
  quietUntil: number;
}

interface Origins { public: string; native: string }
type RecordValue = Record<string, unknown>;
type Tool = typeof readTool | typeof editTool;
interface Call { callID: string; itemID: string; name: Tool }

function object(value: unknown): RecordValue | undefined {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as RecordValue : undefined;
}

function parse(value: unknown): RecordValue | undefined {
  if (typeof value !== "string" || Buffer.byteLength(value) > codexLimits.bodyBytes) return;
  try { return object(JSON.parse(value)); }
  catch { return; }
}

function objects(value: unknown): RecordValue[] | undefined {
  if (!Array.isArray(value)) return;
  const entries = value.map(object);
  return entries.every((entry): entry is RecordValue => entry !== undefined) ? entries : undefined;
}

function loopbackPort(origin: string, scheme: "http" | "https") {
  const match = /^(http|https):\/\/127\.0\.0\.1:([1-9][0-9]{0,4})$/.exec(origin);
  if (match?.[1] !== scheme) return;
  const port = Number(match[2]);
  if (port <= 65535) return port;
}

function validOrigins(origins: Origins) {
  const ingress = loopbackPort(origins.public, "http");
  const egress = loopbackPort(origins.native, "https");
  return ingress !== undefined && egress !== undefined && ingress !== egress;
}

function endpoint(exchange: Exchange, origins: Origins, hop: keyof Origins) {
  return exchange.request.method === "POST" && exchange.request.url === origins[hop] + (hop === "public" ? publicPath : nativePath) &&
    exchange.request.credentialRole === (hop === "public" ? "caller" : "native");
}

function emptyObject(value: unknown) {
  const record = object(value);
  return record !== undefined && Object.keys(record).length === 0;
}

function toolSet(value: unknown, names: readonly Tool[]) {
  const tools = objects(value);
  if (!tools || tools.length !== names.length) return false;
  const seen = new Set<unknown>();
  for (const tool of tools) {
    const schema = object(tool.parameters);
    if (tool.type !== "function" || !names.some(name => tool.name === name) || seen.has(tool.name) ||
        Object.keys(tool).some(key => !["type", "name", "description", "parameters", "strict"].includes(key)) ||
        !schema || schema.type !== "object" || schema.additionalProperties !== false || !emptyObject(schema.properties) ||
        (schema.required !== undefined && (!Array.isArray(schema.required) || schema.required.length !== 0)) ||
        Object.keys(schema).some(key => !["type", "properties", "additionalProperties", "required"].includes(key))) return false;
    seen.add(tool.name);
  }
  return true;
}

function textOutput(value: unknown) {
  if (typeof value === "string") return value;
  const parts = objects(value);
  if (parts?.length === 1 && parts[0].type === "input_text" && typeof parts[0].text === "string" &&
      Object.keys(parts[0]).length === 2) return parts[0].text;
}

function functionCall(value: unknown, name: Tool): Call | undefined {
  const item = object(value);
  if (item?.type === "function_call" && item.name === name && !item.namespace &&
      typeof item.call_id === "string" && item.call_id.length > 0 && item.call_id.length <= 256 &&
      typeof item.id === "string" && item.id.length > 0 && item.id.length <= 256 && item.id !== item.call_id && emptyObject(parse(item.arguments))) {
    return { callID: item.call_id, itemID: item.id, name };
  }
}

function validHistory(items: RecordValue[], hop: keyof Origins, prior: readonly Call[], marker: string, prompt: string) {
  const isMessage = (item: RecordValue) => item.type === "message" || (hop === "native" && item.type === undefined);
  const user = items.filter(item => isMessage(item) && item.role === "user");
  if (user.length !== 1 || textOutput(user[0].content) !== prompt ||
      items.some(item => !isMessage(item) && !["reasoning", "function_call", "function_call_output"].includes(String(item.type)))) return false;
  const history = items.filter(item => item.type === "function_call" || item.type === "function_call_output");
  return history.length === prior.length * 2 && prior.every(({ name, callID }, index) => {
    const call = history[index * 2];
    const result = history[index * 2 + 1];
    return call.type === "function_call" && call.name === name && call.call_id === callID && !call.namespace &&
      emptyObject(parse(call.arguments)) && result.type === "function_call_output" && result.call_id === callID &&
      textOutput(result.output) === (name === readTool ? marker : editReceipt);
  });
}

function requestError(exchange: Exchange, origins: Origins, hop: keyof Origins, tools: readonly Tool[], prior: readonly Call[], marker: string, prompt: string) {
  if (!endpoint(exchange, origins, hop)) return "endpoint-or-auth";
  const body = parse(exchange.request.body);
  if (!body || body.model !== (hop === "public" ? publicModel : nativeModel) || body.store !== false || body.stream !== true ||
      "previous_response_id" in body) return "request-profile";
  const declared = hop === "native" && body.tools === undefined ? [] : body.tools;
  if (!toolSet(declared, tools)) return "tools";
  const { input, ...settings } = body;
  const items = objects(input);
  if (!items || !validHistory(items, hop, prior, marker, prompt)) return "continuation";
  const readCall = prior.find(call => call.name === readTool);
  const checkedItems = items.map(item => {
    if (!readCall || item.type !== "function_call_output" || item.call_id !== readCall.callID || textOutput(item.output) !== marker) return item;
    const { output: _readResult, ...otherFields } = item;
    return otherFields;
  });
  if ([settings, ...checkedItems].some(value => JSON.stringify(value).includes(marker.trimEnd()))) return "marker-disclosed";
}

function readEvents(response: Exchange["response"]) {
  if (response.status !== 200 || response.mediaType !== "text/event-stream" || response.events.length > codexLimits.eventsPerStream) return;
  let bytes = 0;
  const events = [];
  for (const payload of response.events) {
    bytes += Buffer.byteLength(payload);
    if (bytes > codexLimits.bodyBytes) return;
    const event = parse(payload);
    if (!event) return;
    events.push(event);
  }
  if (events[0]?.type === "response.created") return events;
}

const terminals = ["response.completed", "response.incomplete", "response.failed", "error"];
const outputItems = ["response.output_item.added", "response.output_item.done"];

function textDeltas(events: RecordValue[], added: RecordValue, end: number) {
  const item = object(added.item);
  const deltas = events.filter(event => event.type === "response.output_text.delta");
  if (item?.type !== "message" || item.role !== "assistant" || typeof item.id !== "string" || !item.id || added.output_index !== 0 ||
      !deltas.length || deltas.some(event => typeof event.delta !== "string" || event.item_id !== item.id || event.output_index !== 0 ||
        event.content_index !== 0 || events.indexOf(event) <= events.indexOf(added) || events.indexOf(event) >= end)) return;
  return { text: deltas.map(event => event.delta).join(""), count: deltas.length, last: events.indexOf(deltas[deltas.length - 1]) };
}

function messageText(item: RecordValue) {
  const parts = objects(item.content);
  if (item.type === "message" && item.role === "assistant" && parts?.length === 1 && parts[0].type === "output_text" &&
      typeof parts[0].text === "string") return parts[0].text;
}

function completedStream(response: Exchange["response"], marker: string, tool?: Tool): { error: string } | { call?: Call } {
  const events = readEvents(response);
  const last = events?.at(-1);
  const created = events && object(events[0]?.response);
  const done = object(last?.response);
  if (!events || events.filter(event => terminals.includes(String(event.type))).length !== 1 ||
      last?.type !== "response.completed" || done?.status !== "completed" ||
      typeof created?.id !== "string" || !created.id || done.id !== created.id) return { error: "terminal" };
  if (events.some(event => JSON.stringify(event).includes(marker.trimEnd()))) return { error: "marker-disclosed" };
  const output = objects(done.output);
  const items = events.filter(event => outputItems.includes(String(event.type)));
  if (output?.length !== 1 || items.length !== 2 || items[0].type !== outputItems[0] || items[1].type !== outputItems[1] ||
      items[0].output_index !== 0 || items[1].output_index !== 0) {
    return { error: "output-item" };
  }
  const added = object(items[0].item);
  const finished = object(items[1].item);
  if (!added?.id || added.id !== finished?.id || finished.id !== output[0].id) return { error: "output-item" };
  if (tool) {
    const call = functionCall(output[0], tool);
    const finishedCall = functionCall(finished, tool);
    const args = events.filter(event => event.type === "response.function_call_arguments.done");
    if (!call || added.type !== "function_call" || added.name !== tool || added.call_id !== call.callID ||
        finishedCall?.callID !== call.callID || args.length !== 1 || args[0].item_id !== call.itemID || args[0].output_index !== 0 ||
        !emptyObject(parse(args[0].arguments)) || events.indexOf(args[0]) <= events.indexOf(items[0]) ||
        events.indexOf(args[0]) >= events.indexOf(items[1])) return { error: "tool-call" };
    return { call };
  }
  const itemDone = events.indexOf(items[1]);
  const deltas = textDeltas(events, items[0], itemDone);
  const textDone = events.filter(event => event.type === "response.output_text.done");
  if (!deltas?.text || deltas.text !== messageText(finished) || deltas.text !== messageText(output[0]) ||
      textDone.length !== 1 || textDone[0].text !== deltas.text || textDone[0].item_id !== finished.id ||
      textDone[0].output_index !== 0 || textDone[0].content_index !== 0 ||
      events.indexOf(textDone[0]) <= deltas.last || events.indexOf(textDone[0]) >= itemDone) {
    return { error: "final-message" };
  }
  return {};
}

function orderedTimes(...times: number[]) {
  return times.every((time, index) => Number.isFinite(time) && time >= 0 && (index === 0 || time > times[index - 1]));
}

export function verifyCodexReadEdit(origins: Origins, turns: readonly CodexTurn[], task: ReadEditTask, workspace: CodexWorkspace) {
  if (!validOrigins(origins)) return "origin";
  if (turns.length !== codexLimits.readEditPosts) return "public-attempt-count";
  if (turns.some(turn => !turn.id) || new Set(turns.map(turn => turn.id)).size !== turns.length) return "turn-id";
  const history: Call[] = [];
  for (const [index, turn] of turns.entries()) {
    if (turn.native.length !== codexLimits.nativePerPost) return "native-attempt-count";
    const tool = index === 0 ? readTool : index === 1 ? editTool : undefined;
    const calls: Call[] = [];
    for (const hop of ["public", "native"] as const) {
      const exchange = hop === "public" ? turn.public : turn.native[0];
      const problem = requestError(exchange, origins, hop, [readTool, editTool], history, workspace.marker, readEditPrompt);
      if (problem) return `${hop}-${problem}`;
      const result = completedStream(exchange.response, workspace.marker, tool);
      if ("error" in result) return `${hop}-${result.error}`;
      if (result.call) calls.push(result.call);
    }
    if (tool) {
      if (calls.length !== 2 || calls[0].callID !== calls[1].callID || history.some(call => call.callID === calls[0].callID)) return "call-id";
      history.push(calls[0]);
    }
  }
  if (!workspace.unchangedBeforeEdit(turns[1].id)) return "before-edit-checkpoint";
  const finalPost = turns.at(-1)?.publicCompletedAt;
  const { taskID, startedAt, completion, reap } = task;
  if (!taskID || turns.some(turn => turn.taskID !== taskID) || completion?.taskID !== taskID || reap.taskID !== taskID ||
      completion.type !== "turn.completed" || reap.exitCode !== 0 || finalPost === undefined ||
      !orderedTimes(startedAt, finalPost, completion.at, reap.at) || reap.at - startedAt > codexLimits.durationMs) return "task-completion";
  if (!workspace.matches("edited")) return "file-result";
}

function interruptedInOrder(turn: CodexTurn, task: InterruptTask) {
  const { taskID, startedAt, public: ingress, interrupt, native, reap, quietUntil } = task;
  return !!turn.id && !!taskID && turn.taskID === taskID && ingress.turnID === turn.id && native.turnID === turn.id &&
    interrupt.taskID === taskID && reap.taskID === taskID && interrupt.signal === "SIGINT" && interrupt.delivered &&
    native.disposition === "peer-closed" && reap.disposition === "interrupt-acknowledged" &&
    orderedTimes(startedAt, ingress.acceptedAt, native.acceptedAt, native.heldAt, ingress.deltaAt, interrupt.at, native.disconnectedAt, reap.at, quietUntil) &&
    orderedTimes(native.disconnectedAt, native.releasedAt, quietUntil) &&
    native.disconnectedAt - ingress.acceptedAt < codexLimits.routeDeadlineMs &&
    quietUntil - Math.max(native.releasedAt, reap.at) >= codexLimits.interruptQuietMs && quietUntil - startedAt <= codexLimits.durationMs;
}

export function verifyCodexInterrupt(origins: Origins, turns: readonly CodexTurn[], task: InterruptTask, workspace: CodexWorkspace) {
  if (!validOrigins(origins)) return "origin";
  if (turns.length !== codexLimits.interruptPosts) return "public-attempt-count";
  const turn = turns[0];
  if (turn.native.length !== codexLimits.nativePerPost) return "native-attempt-count";
  for (const hop of ["public", "native"] as const) {
    const exchange = hop === "public" ? turn.public : turn.native[0];
    const problem = requestError(exchange, origins, hop, [], [], workspace.marker, interruptPrompt);
    if (problem) return `${hop}-${problem}`;
    const events = readEvents(exchange.response);
    const added = events?.filter(event => event.type === outputItems[0]);
    const deltas = events && added?.length === 1 ? textDeltas(events, added[0], events.length) : undefined;
    if (!events || events.some(event => terminals.includes(String(event.type)) || event.type === outputItems[1] || event.type === "response.output_text.done") ||
        deltas?.count !== 1 || deltas.text !== interruptText) return `${hop}-interrupt-stream`;
  }
  if (!interruptedInOrder(turn, task)) return "interrupt-observation";
  if (!workspace.matches("initial")) return "file-result";
}
