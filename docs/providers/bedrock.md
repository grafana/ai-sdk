# Amazon Bedrock

Use the Bedrock provider when your application calls models through the AWS
Bedrock Converse API. It supports model families including Anthropic, Mistral,
Amazon Nova, and OpenAI, subject to Bedrock availability and each family's
capabilities.

## Install

```bash
go get github.com/grafana/ai-sdk/providers/bedrock
```

## Create a model

```go
model := bedrock.New(
	"us.anthropic.claude-haiku-4-5-20251001-v1:0",
	bedrock.WithRegion("us-east-1"),
)
```

Use the Bedrock model or inference-profile ID provisioned for your account and
region. Cross-region inference profiles commonly include a region-group prefix.
Pass the resulting model to [Generate text from Go](../getting-started/backend-only.md)
or [Full-stack chat](../getting-started/full-stack-chat.md).

## Authenticate

By default, the provider uses the AWS SDK v2 credential chain, including
environment variables, shared configuration, and workload identity. Credentials
are resolved lazily on the first call.

Supply a credential provider when the application already owns AWS
configuration:

```go
awsConfig, err := config.LoadDefaultConfig(ctx)
if err != nil {
	return err
}

model := bedrock.New(modelID,
	bedrock.WithRegion("us-east-1"),
	bedrock.WithCredentials(awsConfig.Credentials),
)
```

For deployments configured for Bedrock bearer-token authentication, use
`WithBearerToken` for a static token or
[`WithBearerTokenFunc`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/bedrock#WithBearerTokenFunc)
when your application rotates tokens. A source is called with the request
context on each attempt, including retries. Failures and empty tokens stop the
request without falling back to environment tokens or SigV4. Configure
`WithSigV4Only` to select signing instead. Do not combine application
credentials and user-controlled model IDs without an authorization boundary.

### Bedrock Mantle Responses

Bedrock Mantle is a separate AWS service with OpenAI-compatible API surfaces.
Use the nested `bedrock/mantle` package for the Responses API rather than
pointing the Converse provider at a Mantle host:

```go
model, err := mantle.NewResponses(
	ctx,
	"openai.gpt-5.6-luna",
	mantle.Config{
		AWSRegion:              "us-east-1",
		AWSCredentialsProvider: awsConfig.Credentials,
	},
)
if err != nil {
	return err
}
```

Most Mantle models use the regional `/v1/responses` route. Some newer models
use AWS's documented `/openai/v1/responses` compatibility route instead. The
maintained exception set currently covers GPT-5.4, GPT-5.5, the documented
GPT-5.6 variants, Grok 4.3 and 4.6, and Gemma 4, including 26B-A4B; the
constructor selects the route from the exact model ID. The allowlist is
intentionally exact because AWS assigns this route per model rather than by
family. When AWS adds a model, verify the Programmatic Access endpoint on its
model card and update both the allowlist and its route test. Requests are signed
with SigV4 service `bedrock-mantle`, using the standard AWS credential chain
when credentials are not supplied explicitly.

For a controlled bearer-authentication rollback, set `Config.APIKey` or
`AWS_BEARER_TOKEN_BEDROCK`. Use `Config.BedrockTokenProvider` instead of a static key
when the application owns token rotation. Explicit bearer and AWS credential
modes are mutually exclusive and fail closed when combined.

A custom `Config.BaseURL` must include the intended API prefix, such as
`https://proxy.example.com/v1` or `https://proxy.example.com/openai/v1`. HTTP
clients, retry settings, and static headers can be passed using OpenAI Go v4
request options. If your code imports the SDK's Bedrock configuration or token
provider types directly, use the v4 `bedrock` package with this constructor;
v3 clients and request options are not interchangeable.

The model reports provider identity `bedrock-mantle.responses`; Responses call
options and continuation metadata remain under the `openai` namespace. Mantle
Chat Completions, including safeguard models, are not yet implemented.

The root `bedrock` package remains a Converse provider. Although it can infer
the `bedrock-mantle` signing service for a Mantle host, it still emits
Converse-shaped requests and must not be used for the Mantle OpenAI-compatible
surface.

## Tag requests for cost attribution

Set `BedrockOptions.RequestMetadata` on a call to attach string tags for Bedrock
invocation-log filtering and cost attribution. Both Converse and ConverseStream
send these tags at the request top level. A nil map omits metadata; an empty
non-nil map sends an empty object. Raw provider options use the same string-only
contract and reject null or non-string values before HTTP. Modern
`amazonBedrock` options take precedence over the legacy `bedrock` namespace as a
whole, so an empty modern object does not inherit legacy metadata. See the
[Bedrock package reference](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/bedrock#BedrockOptions)
for the typed options.

## Protect selected Converse content

When a guardrail should inspect only selected input, attach Bedrock provider
options to individual user text or inline image parts. Enable `guardContent`
on those parts; text parts can also specify qualifiers such as `query` or
`grounding_source`. Other parts stay ordinary. Configure the guardrail itself
with the request-level `guardrailConfig`; selecting content does not replace
that configuration. This applies to both Converse and ConverseStream, but not
to document, video, or S3 URL image parts. See the [Bedrock package reference](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/bedrock)
for the typed part options. Gateway provider-option transport is separate.

## Account for model-family differences

The provider translates common AI SDK messages and tools into Converse requests,
then applies family-specific behavior based on the Bedrock model ID. For opaque
application inference profiles, set the Anthropic model family on the model
when its ID and request options do not identify it. JSON schema requests can
use automatic, native output-format, or synthetic JSON-tool routing; automatic
routing accounts for Bedrock's model-specific native-output reliability and
uses a system JSON instruction for unknown Claude IDs and for Claude models
without strict-tool support when caller tools are present. Native output is
skipped for schemas it cannot represent: recursive references, open objects
such as maps, and more than ten optional properties.
Reasoning, structured output, cache controls, and other provider options may be
supported by one family and ignored with a warning by another.

When portable reasoning and an explicit Bedrock reasoning configuration are both
supplied, explicit effort or budget takes precedence. Only missing values are
derived, so warnings describe the settings actually used. Explicit disabled
thinking suppresses portable reasoning; on provider-default calls, explicit
effort still applies unless the model requires a cap. Both the `amazonBedrock`
namespace and legacy `bedrock` namespace follow these rules without mutating
the caller's options.

For Claude models that accept it, portable `none` or explicit disabled thinking
sends `thinking: {type: "disabled"}`. Claude 3.5 and earlier omit the field.
Models that reject disabled thinking use a supported mode instead: Sonnet 5.5
uses `between_tools`, and base Fable 5 uses adaptive thinking. Fable 5.1,
Fable 5.2 and Opus 5.5 still omit the generated field. The substitution warns
`compatibility` for portable `none` and `unsupported` for explicit disabled
thinking. Only portable `none` defaults adaptive effort to `low` when no
explicit effort is available.

On gpt-oss, portable `none` maps to `low` with a warning. Other OpenAI models
receive `none` unchanged. Nova 2 Lite adds no effort for portable `none`.

Amazon Ergo 1.0 sends portable effort under `reasoning.effort`, preserving
other reasoning fields such as `summary`. It maps `none` and `minimal` to
`low` with a compatibility warning and keeps `low` through `max` unchanged.
Ergo requests omit temperature, topP and stop sequences with unsupported
warnings. The same behavior applies to inference-profile ARNs containing
`amazon.ergo-1.0`; no effort is added when reasoning is unset.

Cache points can be set on a message or on a single content part, and remain
attached only when that message or part contributes content to the Converse
request. When no prepared tools are active, tool calls and results
are removed before message grouping, together with cache points on messages that
become empty; the result includes a `toolContent` warning. Approval bookkeeping
and unsigned reasoning also cannot create cache-only messages. A synthetic JSON
response tool counts as an active tool.

Claude Sonnet 5.5 also rejects forced tool use. A `required` or named tool
choice is sent as `auto` with a warning, and a JSON
schema response that native output cannot represent, or that selects the JSON
tool, uses a system-prompt instruction instead of the forced JSON tool.

## Handle unsupported content

Most unsupported Converse content is dropped with a warning. Some content makes
the request fail before it is sent:

- custom tool-result entries, when tools are active;
- file parts with provider references, non-S3 URLs, or unsupported image,
  video, or document types.

Match these failures with `errors.Is(err, provider.ErrUnsupportedFunctionality)`.
In a fallback chain, the request moves on to the next model. Custom content
from other providers in assistant history, such as compaction items, is ignored.

Validate the capabilities required by your workflow before putting unlike model
families in the same fallback chain.

## Resolve Bedrock IDs through a registry

`bedrock.NewProvider` implements registry-based construction:

```go
models := registry.NewProviderRegistry(map[string]registry.Provider{
	"bedrock": bedrock.NewProvider(bedrock.WithRegion("us-east-1")),
})

model, err := models.LanguageModel("bedrock:" + modelID)
```

The `bedrock:` route is a server-side construction detail. Use a
[AI Gateway model catalog](../../ai-gateway/docs/model-catalog.md) when clients should
see a stable provider-neutral name.

## Scope

The root package covers language-model text generation through Converse and
ConverseStream. The nested `mantle` package covers OpenAI-compatible Responses.
Mantle Chat, embeddings, image generation, reranking, and other Bedrock APIs are
outside the current scope.

## Reference

- [`providers/bedrock`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/bedrock)
- [`providers/bedrock/mantle`](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/bedrock/mantle)
- [AWS Bedrock Converse API](https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_Converse.html)
- [AWS Bedrock Responses API](https://docs.aws.amazon.com/bedrock/latest/userguide/bedrock-mantle.html)
- [AWS Gemma 4 26B-A4B model card](https://docs.aws.amazon.com/bedrock/latest/userguide/model-card-google-gemma-4-26b-a4b.html)

---

← [Anthropic](anthropic.md) · [Docs index](../README.md) · [OpenAI →](openai.md)
