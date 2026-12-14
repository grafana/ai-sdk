import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import {
  NoSuchProviderReferenceError,
  UnsupportedFunctionalityError,
  type LanguageModelV4Prompt,
  type LanguageModelV4ToolResultOutput,
} from "@ai-sdk/provider";

const dataDir = new URL("../testdata/openai-compatible-tool-results/", import.meta.url);
type ContentOutput = Extract<LanguageModelV4ToolResultOutput, { type: "content" }>;
type ContentPart = ContentOutput["value"][number];
type FilePart = Extract<ContentPart, { type: "file" }>;
type WirePart = Exclude<ContentPart, FilePart> | (Omit<FilePart, "data"> & {
  data: Exclude<FilePart["data"], { type: "url" }> | { type: "url"; url: string };
});
type Mode = "default" | "disabled" | "enabled";
type Rejection = "reference" | "unsupported";
type RequestCases = {
  scalarOutputs: Exclude<LanguageModelV4ToolResultOutput, ContentOutput>[];
  cases: { name: string; modes: Mode[]; parts: WirePart[]; reject?: Rejection; resultOptions?: ContentPart["providerOptions"] }[];
};

function toContentPart(part: WirePart): ContentPart {
  if (part.type !== "file") return part;
  const { data } = part;
  return { ...part, data: data.type === "url" ? { ...data, url: new URL(data.url) } : data };
}

async function capture(prompt: LanguageModelV4Prompt, mode: Mode, stream: boolean, reject?: Rejection) {
  const requests: unknown[] = [];
  const model = createOpenAICompatible({
    name: "custom-provider",
    baseURL: "https://example.com/v1",
    includeUsage: true,
    ...(mode === "default" ? {} : { supportsMultiPartToolContent: mode === "enabled" }),
    fetch: async (_input, init) => {
      assert.ok(typeof init?.body === "string");
      requests.push(JSON.parse(init.body));
      return stream
        ? new Response('data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n', {
          headers: { "Content-Type": "text/event-stream" },
        })
        : Response.json({ choices: [{ message: { role: "assistant", content: "ok" }, finish_reason: "stop" }] });
    },
  })("test-model");
  const call = async () => {
    if (stream) {
      const result = await model.doStream({ prompt });
      for await (const part of result.stream) {
        if (part.type === "error") throw part.error;
      }
    } else {
      await model.doGenerate({ prompt });
    }
  };
  if (reject) {
    await assert.rejects(call, reject === "reference"
      ? NoSuchProviderReferenceError.isInstance
      : UnsupportedFunctionalityError.isInstance);
    assert.equal(requests.length, 0);
    return null;
  }
  await call();
  assert.equal(requests.length, 1);
  return requests[0];
}

export async function generateOpenAICompatibleToolResults(): Promise<void> {
  const cases: RequestCases = JSON.parse(readFileSync(new URL("cases.json", dataDir), "utf8"));
  const snapshots = [];
  for (const tc of cases.cases) {
    const prompt: LanguageModelV4Prompt = [{ role: "tool", content: [
      {
        type: "tool-result", toolCallId: "multi", toolName: "lookup",
        output: { type: "content", value: tc.parts.map(toContentPart) },
        providerOptions: tc.resultOptions ?? { openaiCompatible: { tag: "result" } },
      },
      ...cases.scalarOutputs.map((output, i) => ({
        type: "tool-result" as const, toolCallId: `scalar-${i}`, toolName: "lookup", output,
      })),
    ] }];
    for (const mode of tc.modes) {
      const reject = mode === "enabled" ? tc.reject : undefined;
      snapshots.push({ name: tc.name, mode,
        unary: await capture(prompt, mode, false, reject),
        stream: await capture(prompt, mode, true, reject),
      });
    }
  }
  writeFileSync(new URL("expected-requests.jsonl", dataDir), snapshots.map(row => JSON.stringify(row)).join("\n") + "\n");
}
