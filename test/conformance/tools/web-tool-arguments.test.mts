import assert from "node:assert/strict";
import { test } from "node:test";
import { createAnthropic } from "@ai-sdk/anthropic";
import { createOpenAI } from "@ai-sdk/openai";
import { TypeValidationError } from "@ai-sdk/provider";

type Vector = {
  id: `${string}.${string}`;
  args?: Record<string, unknown>;
  wire?: Record<string, unknown>;
};

const vectors: Vector[] = [
  { id: "openai.web_search", wire: {} },
  { id: "openai.web_search", args: { filters: {} }, wire: { filters: {} } },
  {
    id: "openai.web_search",
    args: {
      filters: { allowedDomains: [], blockedDomains: ["example.com"], extension: null },
      externalWebAccess: false,
      userLocation: { type: "approximate", city: "", extension: true },
      extension: 0,
    },
    wire: {
      filters: { allowed_domains: [], blocked_domains: ["example.com"] },
      external_web_access: false,
      user_location: { type: "approximate", city: "" },
    },
  },
  ...[
    { filters: null },
    { filters: [] },
    { filters: { allowedDomains: null } },
    { filters: { blockedDomains: [null] } },
    { externalWebAccess: null },
    { externalWebAccess: "false" },
    { searchContextSize: 0 },
    { searchContextSize: "extra" },
    { userLocation: null },
    { userLocation: {} },
    { userLocation: { type: "approximate", city: false } },
  ].map<Vector>(args => ({ id: "openai.web_search", args })),
  {
    id: "openai.web_search_preview",
    args: { searchContextSize: "low", filters: null, externalWebAccess: 0 },
    wire: { search_context_size: "low" },
  },
  { id: "openai.web_search_preview", args: { searchContextSize: null } },
  { id: "openai.web_search_preview", args: { userLocation: { type: "other" } } },
  ...["20250305", "20260209", "20260318"].flatMap<Vector>(version => [
    { id: `anthropic.web_search_${version}`, wire: { name: "web_search" } },
    {
      id: `anthropic.web_search_${version}`,
      args: { maxUses: 0, userLocation: { type: "approximate", city: "", extra: 42 }, extension: false },
      wire: { name: "web_search", max_uses: 0, user_location: { type: "approximate", city: "" } },
    },
    { id: `anthropic.web_search_${version}`, args: { maxUses: null } },
    { id: `anthropic.web_search_${version}`, args: { allowedDomains: [null] } },
  ]),
  ...["20250910", "20260209", "20260318"].flatMap<Vector>(version => [
    { id: `anthropic.web_fetch_${version}`, wire: { name: "web_fetch" } },
    {
      id: `anthropic.web_fetch_${version}`,
      args: { maxUses: 1.5, maxContentTokens: 1e20, useCache: false, citations: { enabled: false, extra: 42 } },
      wire: {
        name: "web_fetch", max_uses: 1.5, max_content_tokens: 1e20, citations: { enabled: false },
        ...(version === "20260318" ? { use_cache: false } : {}),
      },
    },
    { id: `anthropic.web_fetch_${version}`, args: { maxContentTokens: "1.5" } },
    { id: `anthropic.web_fetch_${version}`, args: { citations: {} } },
  ]),
  ...["web_search_20250305", "web_search_20260209", "web_search_20260318", "web_fetch_20250910", "web_fetch_20260209", "web_fetch_20260318"].flatMap<Vector>(tool => [
    ...[["direct"], [], ["code_execution_20250825", "code_execution_20260120"]].map<Vector>(allowedCallers => ({
      id: `anthropic.${tool}`, args: { allowedCallers },
      wire: { name: tool.startsWith("web_search") ? "web_search" : "web_fetch", allowed_callers: allowedCallers },
    })),
    ...[["bad"], [1], "direct", null, [null]].map<Vector>(allowedCallers => ({
      id: `anthropic.${tool}`, args: { allowedCallers },
    })),
  ]),

];

for (const { id, args, wire } of vectors) {
  test(`pinned synthetic web-tool request: ${id} ${JSON.stringify(args ?? {})}`, async () => {
    let body: { tools: unknown[] } | undefined;
    const isAnthropic = id.startsWith("anthropic.");
    const fetchMock: typeof fetch = async (_input, init) => {
      assert.equal(typeof init?.body, "string");
      body = JSON.parse(init!.body as string);
      const response = isAnthropic
        ? { id: "msg_test", type: "message", role: "assistant", model: "claude-sonnet-4-20250514", content: [], stop_reason: "end_turn", stop_sequence: null, usage: { input_tokens: 1, output_tokens: 1 } }
        : { id: "resp_test", created_at: 0, model: "gpt-4o", object: "response", status: "completed", output: [], usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 } };
      return Response.json(response);
    };
    const config = { apiKey: "not-a-real-key", fetch: fetchMock };
    const model = isAnthropic
      ? createAnthropic(config)("claude-sonnet-4-20250514")
      : createOpenAI(config).responses("gpt-4o");
    const result = model.doGenerate({
      prompt: [{ role: "user", content: [{ type: "text", text: "test" }] }],
      tools: [{ type: "provider", id, name: "custom_web", args: args ?? {} }],
    });

    if (wire === undefined) {
      await assert.rejects(Promise.resolve(result), error => TypeValidationError.isInstance(error));
      assert.equal(body, undefined, "validation must precede transport");
    } else {
      assert.deepEqual((await result).warnings, []);
      assert.deepEqual(body?.tools, [{ type: id.split(".")[1], ...wire }]);
    }
  });
}
