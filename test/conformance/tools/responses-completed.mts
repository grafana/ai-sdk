import assert from "node:assert/strict";
import { isDeepStrictEqual } from "node:util";
import { z } from "zod";
import { type ResponsesDriverInput, withResponsesStream } from "./responses-sdk.mts";

const index = z.number().int().nonnegative();
const id = z.string().regex(/^[a-zA-Z0-9_-]{1,128}$/);
const value = z.string().max(1024);
const part = z.object({ type: z.literal("output_text"), text: value, annotations: z.tuple([]) });
const status = z.enum(["in_progress", "completed"]);
const item = z.discriminatedUnion("type", [
  z.object({ type: z.literal("message"), id, status, role: z.literal("assistant"), content: z.array(part), phase: z.literal("final_answer").nullish() }),
  z.object({ type: z.literal("function_call"), id, status, call_id: id, name: id, arguments: value,
    namespace: z.null().optional(), async: z.literal(false).nullish(), caller: z.strictObject({ type: z.literal("direct") }).nullish() }),
]);
const responseIdentity = z.object({ id, object: z.literal("response"), model: z.string().min(1).max(128),
  error: z.null().optional(), incomplete_details: z.null().optional() });
const startResponse = responseIdentity.extend({ status: z.literal("in_progress"), output: z.tuple([]) });
const completedResponse = responseIdentity.extend({
  status: z.literal("completed"), output: z.tuple([item]),
  usage: z.object({
    input_tokens: index, input_tokens_details: z.object({ cached_tokens: index }),
    output_tokens: index, output_tokens_details: z.object({ reasoning_tokens: index }), total_tokens: index,
  }),
});
const seq = { sequence_number: index };
const position = { ...seq, output_index: z.literal(0) };
const target = { ...position, item_id: id };
const content = { ...target, content_index: z.literal(0) };
const event = z.discriminatedUnion("type", [
  z.object({ ...seq, type: z.literal("response.created"), response: startResponse }),
  z.object({ ...seq, type: z.literal("response.in_progress"), response: startResponse }),
  z.object({ ...seq, type: z.literal("response.completed"), response: completedResponse }),
  z.object({ ...position, type: z.literal("response.output_item.added"), item }),
  z.object({ ...position, type: z.literal("response.output_item.done"), item }),
  z.object({ ...content, type: z.literal("response.content_part.added"), part }),
  z.object({ ...content, type: z.literal("response.content_part.done"), part }),
  z.object({ ...content, type: z.literal("response.output_text.delta"), delta: value.min(1) }),
  z.object({ ...content, type: z.literal("response.output_text.done"), text: value }),
  z.object({ ...target, type: z.literal("response.function_call_arguments.delta"), delta: value.min(1) }),
  z.object({ ...target, type: z.literal("response.function_call_arguments.done"), arguments: value }),
]);
const snapshot = z.object({ ...target, kind: z.enum(["text", "arguments"]), value });
const terminalText = z.object({ response: z.object({ output_text: value.nullish() }) });
type Event = z.infer<typeof event>;
interface CompletedResponseObservation {
  completed: true;
  events: Event[];
  snapshots: z.infer<typeof snapshot>[];
  response: z.infer<typeof completedResponse>;
  outputText: string;
}

export interface CompletedResponseCapture extends CompletedResponseObservation {
  parsed: unknown;
}

function projectEvent(input: unknown): Event {
  const parsed = event.safeParse(input);
  assert.ok(parsed.success, "unexpected event in completed Responses stream");
  return parsed.data;
}

function observeDeltas(body: Event[], kind: "text" | "arguments"): CompletedResponseCapture["snapshots"] {
  const deltaType = kind === "text" ? "response.output_text.delta" : "response.function_call_arguments.delta";
  assert.ok(body.length > 0, "completed Responses item has no deltas");
  let assembled = "";
  return body.map(event => {
    assert.ok(event.type === deltaType, "unexpected completed Responses item lifecycle");
    assembled += event.delta;
    assert.ok(Buffer.byteLength(assembled) <= 1024, "completed Responses assembled value exceeds its byte limit");
    return snapshot.parse({ ...event, kind, value: assembled });
  });
}

export function nativeCompletedResponse(values: readonly unknown[]): CompletedResponseObservation {
  assert.ok(values.length <= 256, "too many completed Responses events");
  const events = values.map(projectEvent);
  assert.ok(events.every((event, i) => event.sequence_number === i), "completed Responses sequence is not contiguous from zero");
  const [created, progress, added] = events;
  const [done, terminal] = events.slice(-2);
  assert.ok(created?.type === "response.created" && progress?.type === "response.in_progress" && terminal?.type === "response.completed",
    "invalid completed Responses lifecycle");
  const response = terminal.response;
  assert.ok([progress.response, response].every(r => r.id === created.response.id && r.model === created.response.model),
    "completed Responses lifecycle changed identity");
  assert.ok(added?.type === "response.output_item.added" && done?.type === "response.output_item.done" &&
    added.item.status === "in_progress" && done.item.status === "completed" && added.item.id === done.item.id &&
    isDeepStrictEqual(done.item, response.output[0]), "completed Responses items do not match the terminal");
  const body = events.slice(3, -2);
  assert.ok(body.every(event => "item_id" in event && event.item_id === done.item.id), "completed Responses content changed item ID");
  const { input_tokens, input_tokens_details, output_tokens, output_tokens_details, total_tokens } = response.usage;
  assert.ok(total_tokens === input_tokens + output_tokens && input_tokens_details.cached_tokens <= input_tokens &&
    output_tokens_details.reasoning_tokens <= output_tokens, "invalid completed Responses usage");

  let outputText = "";
  let snapshots: CompletedResponseCapture["snapshots"];
  if (added.item.type === "message" && done.item.type === "message") {
    const [start] = body;
    const [textDone, partDone] = body.slice(-2);
    assert.ok(added.item.content.length === 0 && done.item.content.length === 1 &&
      start?.type === "response.content_part.added" && start.part.text === "" &&
      textDone?.type === "response.output_text.done" && partDone?.type === "response.content_part.done", "invalid completed Responses text lifecycle");
    snapshots = observeDeltas(body.slice(1, -2), "text");
    outputText = done.item.content[0].text;
    assert.ok(snapshots.at(-1)?.value === outputText && textDone.text === outputText && partDone.part.text === outputText,
      "completed Responses text differs from assembled deltas");
  } else {
    const argsDone = body.at(-1);
    assert.ok(added.item.type === "function_call" && done.item.type === "function_call" &&
      added.item.arguments === "" && added.item.call_id === done.item.call_id && added.item.name === done.item.name &&
      argsDone?.type === "response.function_call_arguments.done", "invalid completed Responses function lifecycle");
    snapshots = observeDeltas(body.slice(0, -1), "arguments");
    assert.ok(snapshots.at(-1)?.value === done.item.arguments && argsDone.arguments === done.item.arguments,
      "completed Responses function arguments differ from assembled deltas");
  }
  const reported = terminalText.safeParse(values.at(-1));
  assert.ok(reported.success && (reported.data.response.output_text == null || reported.data.response.output_text === outputText),
    "completed Responses terminal output_text differs from assembled output");
  return { completed: true, events, snapshots, response, outputText };
}

export function captureCompletedResponse(input: ResponsesDriverInput, signal: AbortSignal) {
  return withResponsesStream(input, signal, async stream => {
    const snapshots: CompletedResponseCapture["snapshots"] = [];
    stream.on("response.output_text.delta", event => snapshots.push(snapshot.parse({ ...event, kind: "text", value: event.snapshot })));
    stream.on("response.function_call_arguments.delta", event => snapshots.push(snapshot.parse({ ...event, kind: "arguments", value: event.snapshot })));
    const events: Event[] = [];
    for await (const event of stream) events.push(projectEvent(event));
    const result = await stream.finalResponse();
    signal.throwIfAborted();
    const output = result.output[0];
    const parsed: unknown = output?.type === "function_call" ? output.parsed_arguments : result.output_parsed;
    return { completed: true, events, snapshots, response: completedResponse.parse(result),
      outputText: value.parse(result.output_text), parsed } satisfies CompletedResponseCapture;
  });
}
