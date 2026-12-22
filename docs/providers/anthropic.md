# Anthropic

Use the Anthropic provider for Claude through the direct Anthropic API or Google
Vertex AI. It supports the common generation, streaming, tool, reasoning, and
structured-output workflows of the core SDK.

## Install

```bash
go get github.com/grafana/ai-sdk/providers/anthropic
```

## Call the direct API

```go
model := anthropic.New(
	os.Getenv("ANTHROPIC_API_KEY"),
	"claude-sonnet-5",
)
```

Pass the model to [Generate text from Go](../getting-started/backend-only.md) or
[Full-stack chat](../getting-started/full-stack-chat.md). Credential errors
appear on the first model call. Create the model once and reuse its underlying
HTTP resources across requests.

For application-managed bearer authentication, construct the direct model
with [`NewWithAuthTokenFunc`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/anthropic#NewWithAuthTokenFunc).
The callback receives the request context on each attempt, including retries.
An error or empty token stops the attempt before sending the request. This
constructor supplies `Authorization` and omits `X-Api-Key` on the request it
builds. It does not use environment or SDK federation credentials or enable
an OAuth beta automatically. Raw SDK middleware and custom HTTP clients are
caller-owned; either can still modify the request before sending it.

## Configure call headers

Use `aisdk.WithHeaders` for request-scoped headers. Ordinary call headers override
configured headers with the same name. Anthropic beta headers instead combine
configured, per-call, and feature-required tokens into a normalized, deduplicated
union. The same behavior applies to direct API and Vertex calls.

Provider-level results retain outbound JSON and response headers for diagnostics.
Core step results omit request bodies by default; see
[how to opt in](../guides/agent-loops.md#inspect-a-steps-model-request).
These captures can contain sensitive prompt or backend data; do not automatically
log or forward them. Raw streaming events are opt-in and remain separate from
normalized content and frontend UI streams.

Direct and Vertex streams use standard SSE framing. If you previously registered
an Anthropic SDK `ssestream` decoder, change the endpoint to return standard SSE
or adapt the body in your configured HTTP transport instead.

## Use Vertex AI

`NewVertex` resolves Google Application Default Credentials and can fail during
setup:

```go
model, err := anthropic.NewVertex(
	ctx,
	"us-east5",
	"my-project",
	"claude-sonnet-5",
)
if err != nil {
	return err
}
```

To authenticate with a service account key instead of Application Default
Credentials, pass the key file's JSON:

```go
model, err := anthropic.NewVertexWithCredentials(
	ctx, "us-east5", "my-project", "claude-sonnet-5", keyJSON,
	anthropic.WithHTTPClient(egressClient),
)
```

Setup checks the key locally without contacting Google. Token exchange starts on
the first model call, so setup success does not prove the key is active or has
access to the model. The constructor never falls back to deployment identity.

Use only trusted key documents. A custom `token_uri` must be a nonempty HTTPS
URL; omit the field to use Google's token endpoint. If credentials come from tenant input,
construct the key document yourself with the fixed Google token endpoint rather
than accepting a tenant-controlled URL. Pass a custom client with `WithHTTPClient`,
not `WithRequestOptions`, so Vertex can layer authorization onto it. See the
[package reference](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/anthropic#NewVertexWithCredentials)
for the key requirements and context lifetime. ADC preserves the deployment
quota project for inference even when you supply an HTTP client; explicit-key
inference does not inherit it.

Keep the constructor context valid while the model is in use. With an explicit
key, or with ADC and `WithHTTPClient`, each model has its own token cache and can
run one exchange at a time. Canceling a call waiting for a token does not send
inference or interrupt another call's wait. The exchange can finish after all
waiters leave. A 30-second exchange deadline and constructor cancellation bound
waiting and the token HTTP requests made through the supplied client. Metadata
credentials use a Google-owned client: a timed-out metadata lookup can still
occupy the model's exchange slot until it returns. ADC without `WithHTTPClient`
keeps the SDK's default transport and synchronous token lookup.

For the managed token path, use `errors.Is(err, anthropic.ErrVertexTokenSource)`
to distinguish token-source failures and the exchange deadline from constructor
errors, call or model cancellation, and inference errors. The SDK preserves
the native cause for trusted diagnostics. Gateway code must replace marked
errors before recording attempts or exposing errors to callers; the cause may
contain credential-provider details.

Both Vertex constructors resolve known aliases to their curated Vertex IDs.
For example, `claude-sonnet-4-5` resolves to `claude-sonnet-4-5@20250929`.
They send all other model IDs unchanged, including bare IDs and IDs with an
explicit version.

If you relied on an implicit `@latest` suffix for an unfamiliar Vertex ID, add
`@latest` explicitly to keep targeting the same version alias. Direct Anthropic
requests are unchanged. The SDK's model lists are advisory; model availability
still depends on your account and region.

To use native output on Vertex, your Google Cloud organization must allow the
`structured_outputs` feature in `constraints/vertexai.allowedPartnerModelFeatures`; see
[Google Cloud's structured-output guide](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/structured-outputs).

For Claude on Microsoft Azure, use the [Azure provider](azure.md).

## Use structured output

In automatic mode, direct Anthropic and Vertex use native `output_config.format`
only when the model supports it and native output can represent the requested
schema. Otherwise the provider sends the original schema on a synthetic JSON tool.

With explicit `StructuredOutputJSONTool` mode on either transport,
models that reject forced tool use, such as `claude-sonnet-5-5`, switch to
native output with a warning only when native output is supported and can
represent the original schema. For recursive schemas, open objects, or schemas
with more than ten optional properties, the provider keeps the JSON response
tool and uses `auto` tool choice instead.

## Enable reasoning deliberately

```go
result := aisdk.StreamText(ctx, model,
	aisdk.WithProviderOptions(anthropic.AnthropicOptions{
		Thinking: &anthropic.ThinkingConfig{
			Type:         anthropic.ThinkingEnabled,
			BudgetTokens: 10_000,
		},
	}),
)
```

Reasoning increases token usage and latency. Decide whether reasoning content
should be forwarded to a frontend; UI streams include it by default unless
configured otherwise.

Anthropic replays signed and redacted reasoning from earlier assistant turns,
but drops unsigned reasoning instead of sending an invalid thinking block.
Set `SendReasoning: new(false)` to omit even authenticated reasoning from the
next request. This does not stop the model from producing new reasoning or
change what the UI displays.

Some models always think and reject forced tool use. On `claude-sonnet-5-5`,
disabled and budget-based thinking, a `required` tool choice, and a named tool
choice all fail at the API. The provider rewrites them instead: root reasoning
`none` sends `between_tools` thinking, the model's lowest setting, and a forced
tool choice is sent as `auto` with an `unsupported` warning. Tell the model in
the prompt to call the tool, and check the result for the tool call.

Claude Opus 5.5, Fable 5.1, and Fable 5.2 also reject disabled and budget-based
thinking and forced tool choice. They do not support sampling parameters. Use
effort instead of a thinking budget; portable reasoning `none` uses low effort
rather than disabling thinking.

### Computer toolset

On the direct Anthropic API, declare `anthropic.computer_toolset_20260801` as a
provider tool with an application-chosen name. In its `configs` argument you
can disable individual members with `enabled: false` or defer loading them with
`deferLoading: true`. Tool calls use your application name and identify the
provider-selected member in the input's `action` field. Use automatic tool
choice with the toolset.

The provider translates tool calls and results but does not operate a computer.
Your application controls whether and how it executes each action. Use the
tool's `ValidateInput` hook for action-specific argument checks before
execution. Toolset acceptance on Vertex and Foundry has not been verified.
The Bedrock Converse adapter does not support this toolset.

When using `aisdk.CloseUnresolvedToolCalls` to continue a turn, keep the toolset
declaration on the next request. If you remove it, pass the call's Anthropic
`toolsetName` metadata in the generated tool result's provider options.

### Other request controls

Anthropic-specific options also cover prompt caching, inference speed and
placement, effort, beta features, remote MCP servers, containers, task budgets,
and tool streaming. Enable only options supported by the chosen model and
endpoint. Use an opaque user ID in request metadata, not an email address or
other personal information.

Large-default-output unary calls need a context deadline or an explicit
Anthropic request timeout; otherwise the underlying client may require
streaming. See [Retry and timeout](../guides/retry-and-timeout.md).

When configuring remote MCP servers, use pointer fields to distinguish omitted
authorization tokens and `enabled` from explicit empty strings or false. A
non-nil empty `allowedTools` slice sends an empty list. Configure servers only
for authorized callers and models, and protect tokens in request metadata.

### Agent skills

`Container.Skills` loads Anthropic agent skills, such as `pptx`, into the
code-execution container. Skills run inside code execution, so send the
`code_execution_20250825` or `code_execution_20260120` provider tool with them;
without it, the request still goes out and carries an `other` warning.

```go
anthropic.AnthropicOptions{
	Container: &anthropic.Container{Skills: []anthropic.ContainerSkill{
		{Type: anthropic.ContainerSkillAnthropic, SkillID: "pptx"},
		{Type: anthropic.ContainerSkillCustom, ProviderReference: map[string]string{"anthropic": "skill_01..."}},
	}},
}
```

An Anthropic skill sets `SkillID`. A custom skill, uploaded to your Anthropic
workspace, sets `ProviderReference` with an `anthropic` entry; a custom skill
without a non-empty `anthropic` entry, or a skill of another type, fails before
the request is sent. An empty `Version` selects the latest version. The provider
adds the code-execution, skills and Files API betas.

## Avoid duplicate retry policy

The underlying Anthropic Go client retries by default, and the core SDK has its
own retry layer. Choose one owner so attempts and latency do not multiply. See
[Retry and timeout](../guides/retry-and-timeout.md).

## Reference

- [`providers/anthropic`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/anthropic)
- [`AnthropicOptions`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/anthropic#AnthropicOptions)

---

← [Provider overview](overview.md) · [Docs index](../README.md) · [Amazon Bedrock →](bedrock.md)
