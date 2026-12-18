# Call Grafana AI Gateway from Go

Use the Grafana provider to call Grafana AI Gateway from your application
server. You select a model, then use the same generation, streaming and tool
APIs as with any other provider. Which models and features you get depends on
how your Gateway is configured.

```bash
go get github.com/grafana/ai-sdk github.com/grafana/ai-sdk/providers/grafana
```

Keep Gateway and model-provider credentials on your server, not in browser code.

For the server-side flow, see [Gateway architecture](../concepts/gateway-architecture.md)
and the [glossary](../concepts/gateway-glossary.md).

## Inspect raw provider events

Pass `aisdk.WithIncludeRawChunks()` to `StreamText` (or set `IncludeRawChunks`
on direct `DoStream` calls) to receive the selected provider's native stream
events as `aisdk.StreamRaw` parts, in order with the normalized parts. Without
the option, the Gateway sends no raw events. Unary calls accept the option and
return no raw output.

Raw events are for debugging. Their shape is whatever the provider sends and can
change without notice, so do not build application logic on them. Events keep
their JSON values but not their exact bytes: whitespace, key order and escaping
can differ from the provider's. The Gateway trims surrounding whitespace before
validating a raw value. If the value is absent or empty after trimming, the
Gateway forwards the raw part without a value. It drops the part if the trimmed
value has invalid JSON syntax, invalid UTF-8, unpaired escaped Unicode
surrogates, or duplicate object member names after unescaping. Provider error
events pass through and can contain more detail than the Gateway's own errors.
Treat raw events as sensitive. The Gateway does not log or export them.

The Gateway removes MCP tool credentials that OpenAI echoes from your request
before it sends an event: headers, the authorization value, and credential
query parameters in the server URL.

Raw events are never truncated, and their size does not end a stream. The
Gateway does not limit the size of a provider stream, but the stream idle
limit bounds gaps between provider parts.

Grafana 13.4+ lets unary and streaming calls on the
[eight inference operations](../../ai-gateway/README.md#request-duration) run
past 60 seconds. The Gateway's `inference_request_budget` (4 minutes 30 seconds
by default) still bounds execution. Older supported Grafana versions retain
the 60-second route timeout. An earlier deadline still takes precedence,
and a Grafana or proxy restart can interrupt an in-progress call.

## Authenticate the client

Choose the constructor for your credential:

- `NewWithServiceAccountToken` for a Grafana service account token.
- `NewWithAccessToken` for an access token you obtain and refresh yourself.
- `NewWithTokenExchange` for a Grafana service with a Cloud access policy
  token, or an App Platform app with the token exchange Grafana gives its
  backend.

With a service account or your own access token, use the namespaced Gateway URL
or the full catalog URL shown on the overview page. The catalog URL ends in
`/namespaces/<namespace>/modelcatalogs/<name>`. With token exchange, keep the
Gateway API root (without `/namespaces/<namespace>`). Set `WithNamespace` on
the call context to select a stack, `WithCatalog` to select a stored catalog
there, and `WithOnBehalfOf` to call for a user. See
[Call a stored stack catalog](../guides/gateway-authentication.md#call-a-stored-stack-catalog).

Catalog discovery and model calls use only the selected catalog's models and
keys. Grafana reports denied access (`403`) and missing catalogs (`404`) as
Kubernetes `Status` documents; the client returns a `*provider.APICallError`
with that status, not a `*grafana.GatewayError`.

```go
client, err := grafana.NewWithServiceAccountToken(grafana.ServiceAccountConfig{
	Token:   os.Getenv("GRAFANA_SERVICE_ACCOUNT_TOKEN"),
	BaseURL: gatewayURL,
})
if err != nil {
	return err
}
```

[Authenticate to Grafana AI Gateway](../guides/gateway-authentication.md)
explains which credential to use and what access it gets, with Go and
TypeScript examples. Use HTTPS, and let the client add authentication rather
than setting headers on individual calls.

## Generate or stream a response

Pass a model ID from your Gateway's model list to `client.LanguageModel`:

```go
model, err := client.LanguageModel(modelID)
if err != nil {
	return err
}
result, err := aisdk.GenerateText(ctx, model,
	aisdk.WithModelMessages(provider.UserText("Summarize this incident.")),
)
if err != nil {
	return err
}
fmt.Println(result.Text)
```

Use `aisdk.StreamText` to receive text as it arrives. See
[Generate text from Go](../getting-started/backend-only.md#stream-text-as-it-arrives)
for how to consume a stream, or [Full-stack chat](../getting-started/full-stack-chat.md)
to stream a response to your frontend. Always consume or cancel a stream.

If you bring your own provider key, select models differently; see
[Use your own provider credentials](#use-your-own-provider-credentials).

## Discover and select public models

List the configured models to build a model picker:

```go
rows, err := client.ListModels(ctx)
if err != nil {
	return err
}
for _, row := range rows {
	fmt.Println(row.ID, row.Name)
	if row.Gateway != nil {
		fmt.Println(row.Gateway.Aliases)
	}
}
```

Pass a row's ID or one of its aliases to `client.LanguageModel`. An alias is
another name for the same model, so it has no row of its own.

`row.Gateway` can also list the model's primary provider and its fallbacks.
Check for nil before using it. It describes the configuration, not which
provider answered a past call, and it does not mean the providers are
available. Always call the model by its ID, not by a provider's model name.

Callers that can only bring their own provider key, such as users in Grafana
Cloud, get an invalid request error instead, because their provider account
decides which models exist.

### List models from TypeScript

Use `getAvailableModels()` on the Vercel Gateway client to list model IDs. To
also get aliases and provider choices, copy
[`configured-discovery.ts`](../../ai-gateway/examples/configured-discovery.ts)
into your server application:

```ts
import { fetchConfiguredModels } from "./configured-discovery";

const { models } = await fetchConfiguredModels({
  baseURL,
  headers: { Authorization: `Bearer ${serviceAccountToken}` },
  signal,
});
const aliases = models[0]?.gateway?.aliases;
```

A Grafana service can send its exchanged token in `X-Access-Token` instead of
`Authorization`, but never both.

### Handle large catalogs

Listing returns the whole catalog or an error, never part of it. The Go client
reads the catalog through a fixed limit far above the Gateway's own catalog
limits, so it accepts any catalog the Gateway serves. The TypeScript helper's
`maxBytes` can only lower its limit, so if a catalog is too large for it, ask
your Gateway administrator to publish fewer models.

To combine the Gateway with other providers, see
[Fallback and registry](../guides/fallback-and-registry.md).

## Offer Grafana models and customer catalogs

A Grafana plugin can offer the models its Gateway serves, and let each customer
opt in to their own [stored catalog](../../ai-gateway/README.md#store-model-catalogs-in-grafana)
with their own provider keys:

- **Select the route as well as the model.** With token exchange, use one
  client for both routes and select the customer's catalog in the call context.
  With a service account or caller-managed access token, use one client per
  route, with either the Gateway URL or the catalog URL as its base URL.
  The same model ID can refer to different models on different routes.
- **Store the customer's choice in your plugin's settings,** such as the
  catalog name and model ID, and select the route and model from it.
- **Grafana's models** need the credential the
  [authentication guide](../guides/gateway-authentication.md) gives your
  backend, usually token exchange. In Grafana Cloud they are served only to the
  Grafana services the Gateway allows.
- **For customer catalogs,** use `WithCatalog` with token exchange or pass the
  catalog URL to `NewWithServiceAccountToken` or `NewWithAccessToken`. To call
  as a service account, give it the Editor role or another role that includes
  `aigateway:modelinvoker`.
- **On behalf of a user,** Grafana checks both the caller and the user: the
  token must be allowed to use `aigateway.ext.grafana.app/modelcatalogs:get`
  on the user's behalf, and the user needs `aigateway:modelinvoker`, which
  Editors and Admins have.
- **Don't fall back from a customer's model to Grafana's.** The customer chose
  their own provider account, for its terms, data handling or billing. Falling
  back would send their prompts to a provider they didn't choose and hide a
  broken catalog. Report the error, such as the `424` for a catalog the Gateway
  can't use, and let them fix it or switch in your settings. The Gateway never
  crosses routes itself: a catalog's fallbacks stay within that catalog.

With token exchange, start with the [app's call context for the stack and user](../guides/gateway-authentication.md#call-from-an-app-platform-app).
Select the catalog only when the customer opts in:

```go
modelID := settings.GrafanaModel
if settings.Catalog != "" {
	ctx = grafana.WithCatalog(ctx, settings.Catalog)
	modelID = settings.CatalogModel
}
model, err := gatewayClient.LanguageModel(modelID)
if err != nil {
	return err
}
```

Use `ctx` for discovery and model calls. With a service-account token, select
between the existing Gateway client and a client with a fixed catalog URL:

```go
client, modelID := gatewayClient, settings.GrafanaModel
if settings.Catalog != "" {
	client, err = grafana.NewWithServiceAccountToken(grafana.ServiceAccountConfig{
		Token:   os.Getenv("GRAFANA_SERVICE_ACCOUNT_TOKEN"),
		BaseURL: gatewayURL + "/modelcatalogs/" + url.PathEscape(settings.Catalog),
	})
	if err != nil {
		return err
	}
	modelID = settings.CatalogModel
}
model, err := client.LanguageModel(modelID)
if err != nil {
	return err
}
```

`gatewayClient` is the client for Grafana's models, and `gatewayURL` is the
Gateway URL including `/namespaces/<namespace>`. Grafana Cloud doesn't store
catalog keys yet, so catalogs with keys are refused there; see
[Call a stored catalog](../../ai-gateway/README.md#call-a-stored-catalog).

## Configure fallback

Your Gateway administrator can put a primary model and ordered backups behind
one model ID. Your application keeps using that ID, and the Gateway tries the
backups when the primary fails. Each call starts with the primary again,
including follow-up calls in a tool loop.

Once a provider has started answering, the Gateway does not switch providers
for that call. A stream can therefore fail without trying a backup. A failed
attempt may already have cost money or run a provider-hosted tool, so fallback
and your own retries can repeat work. Avoid automatic retries for operations
that must not run twice.

To see which models were tried, read the
[execution overview](#inspect-execution-overviews-and-failures).

## Use Anthropic server-side fallback

Anthropic can retry a turn its safety classifiers refuse on another model,
inside the same request. Ask for it with `providerOptions.anthropic.fallbacks`,
either a list of fallback models or `"default"`, which lets Anthropic choose:

```go
result, err := aisdk.GenerateText(ctx, model,
	aisdk.WithModelMessages(provider.UserText("Summarize this incident.")),
	aisdk.WithProviderOptions(anthropic.AnthropicOptions{
		Fallbacks: &anthropic.FallbackConfig{Chain: []anthropic.Fallback{{Model: "claude-opus-4-8"}}},
	}),
)
```

Use `anthropic.DefaultFallbacks()` for `"default"`. From a Vercel server:

```ts
const result = await generateText({
  model: gateway("grafana/assistant"),
  prompt: "Summarize this incident.",
  providerOptions: {
    anthropic: { fallbacks: [{ model: "claude-opus-4-8", max_tokens: 2048 }] },
  },
});
```

With configured models, your Gateway administrator decides what each provider
of a model allows. A call is refused with an invalid request error, before the
provider is called, when it names a model the provider does not allow, names
a model twice, or sends `"default"` that is not allowed. The policy grants
models, not their settings: `max_tokens`, `thinking` and `speed` in each entry
are yours to choose, and can raise the cost.

It combines with [Gateway fallback](#configure-fallback) and
[routing](#route-a-call-to-other-models-and-providers) per attempt:

- Each configured provider of a model, and each provider a routed call reaches,
  applies its own policy. A provider that refuses is skipped like a failed
  one, and the Gateway tries the next. If none allows the call, it fails.
- A provider that is not Anthropic ignores `anthropic` options, so it answers
  without server-side fallback.
- Routes that share a provider and model are tried once, under the one policy
  the administrator must give that provider and model in every route.

Calls with [your own key](#use-your-own-provider-credentials) to direct
Anthropic send `fallbacks` unchanged, without any Gateway policy; your account
pays for the fallback model, including the one Anthropic chooses for
`"default"`. Either way, when Anthropic switches models, the execution
overview reports the model that answered as `servedModelId`.

## Use your own provider credentials

When you bring your own key (BYOK), the Gateway calls the provider with your
provider account. This is how users and service accounts call the Gateway in
Grafana Cloud. Select the provider's own model as `provider/model`, such as
`openai/gpt-5`, and send your key with every call:

```go
model, err := client.LanguageModel("openai/gpt-5")
if err != nil {
	return err
}
result, err := aisdk.GenerateText(ctx, model,
	aisdk.WithModelMessages(provider.UserText("Summarize this incident.")),
	aisdk.WithProviderOptions(grafana.GatewayOptions{
		BYOK: map[string][]grafana.BYOKAccount{
			"openai": {{APIKey: apiKey}},
		},
	}),
)
if err != nil {
	return err
}
fmt.Println(result.Text)
```

From a Vercel server, pass the same data:

```ts
import { generateText } from "ai";

const result = await generateText({
  model: gateway("openai/gpt-5"),
  prompt: "Summarize this incident.",
  providerOptions: {
    gateway: { byok: { openai: [{ apiKey }] } },
    openai: { store: false },
  },
});
```

Read `apiKey` from your server's secret store. Other provider settings still go
under the provider's own options, such as `openai`.

- Send the key on every call, including follow-up calls in a conversation.
- List several accounts in priority order. An eligible failure can advance the
  chain before commitment; a non-retryable inference authentication failure
  stops it.
- For direct Anthropic and OpenAI, leave out `baseURL` to use the provider's own endpoint. Another endpoint
  must be one the operator lists in
  [`custom_endpoints`](../../ai-gateway/README.md#custom-endpoints); any other
  gets the `400` BYOK credentials error, which doesn't name the endpoint.
- OpenAI accounts can also set `organization` and `project`.

Calls with your own key do not use the Gateway's configured models or aliases.
To see the observed provider/model attempts in order, read the
[execution overview](#inspect-execution-overviews-and-failures). It does not name your accounts.

### Use Claude on Vertex with request credentials

Select `vertex/anthropic/claude-sonnet-4-6` (or another Claude model available
to your Google project). Use the same `vertex/anthropic/<model>` form in
`gateway.models` for a Vertex fallback. The publisher segment must be exactly
`anthropic`; the Gateway rejects `vertex/<model>` rather than inferring one.
Routing controls `order` and `only` still use `vertex`.

Supply `project`, `location`, and `googleCredentials` under
`providerOptions.gateway.byok.vertex`. Publisher belongs to the selector,
not the credential object:

```ts
providerOptions: {
  gateway: {
    byok: {
      vertex: [{ project, location, googleCredentials: { clientEmail, privateKey } }],
    },
  },
}
```

In Go, set `BYOK["vertex"]` to ordered `grafana.BYOKAccount` values with
`Project`, `Location`, and `GoogleCredentials: &grafana.BYOKGoogleCredentials{ClientEmail: clientEmail, PrivateKey: privateKey}`.
Use only the email and private key from your server's service-account secret,
not the full key document. The Gateway exchanges the key at Google's fixed
OAuth endpoint and sends only the resulting bearer token to the built-in Vertex
endpoint. Vertex BYOK does not accept `baseURL`, deployment identity, operator
credentials, or saved accounts. It does not provide model discovery.

Malformed accounts, including unused accounts in the request, fail before any
exchange. An OAuth account rejection such as `invalid_grant` can advance to the
next candidate before inference. An ordinary non-retryable Vertex inference
401 or 403 stops the chain. No subsequent account starts after stream
commitment, including after an error in the selected stream.

Both clients retain submitted credentials in their local `request.body` for
unary and streaming calls. Do not log that object directly. Omit credentials
from any copy you capture, or use credential-aware Go logger redaction.
This local metadata is not a reflection from the Gateway.

### Bring a Bedrock account

On the Cloud ProviderWire route, select `bedrock/<model-id>` or
`bedrock/<inference-profile-id-or-ARN>` and send `accessKeyId` and
`secretAccessKey` under `providerOptions.gateway.byok.bedrock`. With the Go
client, use the corresponding fields of `grafana.BYOKAccount`. In TypeScript,
put the account in the array as `{ accessKeyId, secretAccessKey, region }`.

`region` is optional: Grafana defaults it to `us-east-1`. The region determines
both the HTTPS Bedrock Runtime endpoint and the SigV4 signing region. An
explicit `baseURL` equal to that native endpoint counts as unset; another
region, path, port or proxy is refused even if the operator lists it. AWS may
route a cross-region inference profile beyond the endpoint's region.

This Grafana request contract rejects a submitted `sessionToken`, including an
empty or null value. This is not a statement about AWS STS or Vercel's service.
The Gateway never substitutes ambient credentials or an operator or saved
account. The request options and local request metadata or errors returned by
either client may still contain the submitted credentials. Don't log those
objects directly; use credential-aware capture.

## Route a call to other models and providers

For one call, you can name fallback models and prefer or restrict providers.
These controls use the same names as the Vercel AI Gateway, under
`providerOptions.gateway`:

- `models` lists fallback model IDs. The Gateway tries the model you selected
  first, with all of its providers, then each listed model in order.
- `order` lists providers to try first. Within each model, matching providers
  move to the front in that order, and the others follow in their usual order.
  It does not remove providers.
- `only` lists the only providers to use. It applies to each model before
  `order`. A model with none of these providers is skipped.

```go
result, err := aisdk.GenerateText(ctx, model,
	aisdk.WithModelMessages(provider.UserText("Summarize this incident.")),
	aisdk.WithProviderOptions(grafana.GatewayOptions{
		Models: []string{"grafana/backup"},
		Order:  []string{"anthropic"},
	}),
)
```

```ts
import type { GatewayProviderOptions } from "@ai-sdk/gateway";
import { generateText } from "ai";

const result = await generateText({
  model: gateway("grafana/assistant"),
  prompt: "Summarize this incident.",
  providerOptions: {
    gateway: { models: ["grafana/backup"], order: ["anthropic"] } satisfies GatewayProviderOptions,
  },
});
```

Which names you can use depends on how you call the Gateway:

- With configured models, `models` entries are model IDs or aliases from
  [model discovery](#discover-and-select-public-models). Provider names are the
  `provider` values discovery reports for each model, such as `anthropic`,
  `openai` or a compatible provider's name, not the names of configured
  provider accounts.
- With your own keys, `models` entries are `provider/model` selectors, and you
  must send keys under `byok` for each provider you name. The Gateway never
  uses its own provider accounts for your calls.

The controls never add destinations: you can only reach models and accounts
you could already call directly. A call tries at most 8 providers in total;
each provider and model is tried once, even when several routes share it.
Everything else about the call still applies to every attempt: each provider
reads its own options, such as `anthropic` or `openai`, each model applies its
own [skills policy](#anthropic-agent-skills), and the
[fallback rules](#configure-fallback) about committed output are the same.

The Gateway checks the controls before calling any provider, and rejects:

- with configured models, a `models` entry it cannot find, with a model not
  found error;
- with your own keys, a `models` entry that is not a supported
  `provider/model` selector or names a provider you sent no keys for, with an
  invalid request error;
- an `only` list that leaves no provider, a list with an entry that is not a
  non-empty string, a conditional `models` entry, or a call that would try more
  than 8 providers, with an invalid request error;
- any other control, such as `sort`, `user`, `tags`, `zeroDataRetention` or
  `providerTimeouts`, with an invalid request error, rather than ignoring it.

The Go client does not check these values itself, and its `GatewayOptions`
has only the controls the Gateway supports. To see how a call was routed, read
the [routing summary](#inspect-execution-overviews-and-failures).

## Keep credentials out of logs

Call options and request details can contain the provider keys you send. Do
not log them, and do not send them to browsers or telemetry.

The [structured logging middleware](../middleware/structured-logging.md)
redacts fields such as `apiKey` and authentication headers. Add your own
sensitive fields with `DefaultRedactorWithExtraKeys` or `RedactorFunc`.
Redaction does not catch a key that a provider repeats in its response text,
so start with metadata-only logging.

## Configure provider-specific settings

Use `aisdk.WithProviderOptions` for settings such as Claude thinking or OpenAI
reasoning effort; see the [Anthropic](anthropic.md#enable-reasoning-deliberately)
and [OpenAI](openai.md#configure-a-call) examples. Choose a model that supports
the files, tools and settings your application needs. With fallback, include
settings for each provider that may receive the call.

For an [operator Bedrock route](#configure-an-operator-bedrock-model),
ProviderWire V4 accepts the Bedrock `amazonBedrock` option namespace and the
legacy `bedrock` alias. A non-null modern entry takes precedence. Supported
settings include request metadata, guardrails, service tier and model-specific
inference fields. Native fields cannot replace the mapped messages, tool
ownership or selected AWS project. Reasoning signatures are opaque: replay
them with the returned reasoning in the same conversation on a compatible
Bedrock model. Chat Completions and Anthropic Messages do not carry that
continuation metadata.

## Configure an operator Bedrock model

An operator can change the backend for an existing public alias without
changing caller credentials or its Gateway protocol. Add these entries to the
operator's model catalog:

```yaml
providers:
  aws-east: { type: bedrock, region: us-east-2 }
models:
  balanced:
    name: Balanced
    aliases: [assistant]
    primary: { provider: aws-east, model: 'us.anthropic.claude-sonnet-4-6' }
```

Set `region` explicitly on each instance. Use a Converse model ID or an
inference profile ID or ARN. The plugin signs requests to the regional Bedrock
Runtime endpoint using its AWS workload credential chain. Neither `apiKeyEnv`
nor `baseURL` is supported for Bedrock; ambient bearer, region and inference
endpoint settings do not override the instance. Give the workload
`bedrock:InvokeModel` for unary calls and `bedrock:InvokeModelWithResponseStream`
for streaming, scoped to the authorized models or profiles and their required
resources. See [AWS Converse permissions](https://docs.aws.amazon.com/bedrock/latest/userguide/conversation-inference.html).

Startup checks the catalog without contacting AWS or checking invocation
permissions. Only callers authorized for the operator catalog can discover
and invoke these IDs and aliases with the operator's workload identity. A
[saved stack catalog](../../ai-gateway/docs/model-catalog.md#save-a-bedrock-provider-through-the-resource-api)
uses its own credentials instead. [Bedrock BYOK](#bring-a-bedrock-account) uses only the request credentials.
To roll back, restore the previous target for the alias and remove the operator
Bedrock instance when no routes use it.

## Configure an operator Bedrock Mantle model

Use a named instance per region. Map each public model and its aliases to a
bare Mantle model ID (not a Converse profile ID or ARN). The same route can
mix Mantle with other providers as primary or fallback.

```yaml
providers:
  mantle-east-1: { type: bedrock-mantle, region: us-east-1 }
  mantle-east-2: { type: bedrock-mantle, region: us-east-2 }
models:
  grafana/gpt-6-luna:
    name: GPT-6 Luna
    aliases: [luna]
    primary: { provider: mantle-east-1, model: openai.gpt-6-luna }
  grafana/gpt-oss-20b:
    name: GPT OSS 20B
    primary: { provider: mantle-east-2, model: openai.gpt-oss-20b }
```

The only instance settings are `type` and `region`. The SDK selects the
regional Mantle HTTPS Responses endpoint and signs with the deployment's AWS
workload credentials for the `bedrock-mantle` service. Ambient bearer,
inference endpoint and region overrides do not change that choice.
AWS [documents the IAM grants for Mantle inference](https://docs.aws.amazon.com/bedrock/latest/userguide/inference.html):
`bedrock-mantle:CreateInference` for both unary and streaming, plus
`bedrock-mantle:GetProject`, `bedrock-mantle:ListProjects` and
`bedrock-mantle:ListTagsForResource` for project access. These are not the
Bedrock Converse permissions. Allow outbound HTTPS to the regional Mantle
endpoint. Startup and discovery do not contact AWS; verify workload permissions
and Responses support for each model and region before serving traffic.

Call listed models through ProviderWire V4 or the
[Chat Completions subset](../guides/openai-chat-completions.md). Mantle uses
the `openai` option and metadata namespace. The
[Anthropic Messages subset](../guides/anthropic-messages.md) treats Mantle like
direct OpenAI Responses, including disabling storage; Anthropic-specific
features do not become available. Both native inbound subsets translate
to outbound Responses, not Mantle Chat Completions or Anthropic Messages.
There is no inbound Responses route. Only authorized operator-catalog callers
can use these candidates; BYOK, saved stack catalogs and unlisted models
cannot use them.

Discovery and the routing summary use `bedrock-mantle`; pass that slug in
`gateway.order` or `gateway.only`. The slug matches all Mantle instances, not
one region or instance name. Execution attempts report
`bedrock-mantle.responses`. Change the listed primary or fallback to switch
providers without changing the public ID.

## Configure Claude on Microsoft Foundry

A named Foundry instance can be the primary or a fallback behind the same
public ID or alias as any other operator model. Add it to the operator catalog:

```yaml
providers:
  foundry:
    type: azure-foundry
    baseURL: https://my-resource.services.ai.azure.com/anthropic
    apiKeyEnv: FOUNDRY_API_KEY
models:
  grafana/claude-sonnet-5-5:
    name: Claude Sonnet 5.5
    aliases: [assistant]
    primary:
      provider: foundry
      model: claude-sonnet-5-5
      deployment: assistant-sonnet
```

Use the Foundry HTTPS resource host or its `/anthropic` root, not the full
`/v1/messages` route. Expose the key as the named environment variable to
the Gateway process; do not put the key in YAML. Startup validates the
configuration without probing Foundry. It does not verify permissions,
deployment availability, or that the deployment matches the configured Claude
model. Use a bare Claude ID and a deployment name that starts with an ASCII
letter or digit, followed by letters, digits, dots, underscores, or hyphens.

Call by the public ID or an alias through ProviderWire V4, Anthropic Messages,
or OpenAI Chat Completions. For requests with routing controls, use `azure`
in `gateway.only` and `gateway.order`, not the instance name or provider type.
Authorized discovery lists the configured candidates without probing Azure.
The native request sends `deployment` as its model. ProviderWire and Chat
report the canonical Claude ID as native model identity, while Messages
continues to report the public catalog ID.

Only listed Claude targets are supported. `serveAllModels`, `modelBlocklist`,
Anthropic `skills` and `serverFallbacks` are not supported for Foundry. Use
Gateway fallbacks instead. Microsoft Entra identity, request BYOK, saved
stack catalogs, and other Foundry model families are not supported.

## Structured output

The SDK's [structured output helpers](../guides/structured-output.md) work with
the Gateway in generated and streamed calls. Schemas need an object at the
root. The model returns JSON text, and the SDK parses and validates it.

Schema support depends on the provider. OpenAI and Anthropic models follow the
schema natively. Models from OpenAI-compatible providers follow the schema when
the operator sets `supportsStructuredOutputs: true` on that provider. Otherwise
they use JSON mode and return a warning when you supply a schema.

`provider.ResponseFormat.Name` is a pointer: use `new("answer")` to set a name.
See the [provider reference](https://pkg.go.dev/github.com/grafana/ai-sdk/provider#ResponseFormat).

## Function tools

Define tools in your application to let the model look up data or call APIs.
Your application runs them and returns their results to the model. See
[Tools](../guides/tools.md) and [Agent loops](../guides/agent-loops.md). The
Gateway keeps no conversation state, so send the history each call needs.

## Provider-defined tools

Some tools run on the provider. Check `providerExecuted` on returned tool
calls, and do not run a call your application received already executed. A
preliminary tool result is a preview; wait for the final result.

Configure provider-hosted MCP tools through the provider's options; see the
[Anthropic](anthropic.md) and [OpenAI](openai.md#use-built-in-tools) guides.
For Anthropic MCP, give each server a distinct name and an HTTPS URL without
credentials. Send the server configuration again on each follow-up call,
together with earlier calls, results and provider metadata.

When a provider asks for approval, approve or deny it and continue the
conversation, in generated or streamed calls. The approval ID is different
from the tool call ID. The Gateway does not store approvals.

For OpenAI hosted MCP, link the approval to its tool call before you continue:
find the provider-executed tool call whose ID matches the approval's
`toolCallId`, and set that call's `providerOptions.openai.approvalRequestId` to
the `approvalId`. The SDK does not do this for you.

`ToolResultOutput.Reason` is a pointer, so a denied tool call can tell an
absent reason (nil) from an empty one (`new("")`).

### Anthropic agent skills

Send Anthropic agent skills under `providerOptions.anthropic.container.skills`,
together with the code-execution tool; see the [Anthropic](anthropic.md#agent-skills)
guide. A call can carry at most 20 distinct skills.

- **Configured models** allow only the skills your Gateway administrator lists
  for that model; other skills fail with an invalid-request error before the
  provider is called. The version must match the allowed entry exactly: a
  call without a version matches only an entry without versions, and `latest`
  is matched literally. A listed custom skill is shared by every caller of the
  model.
- **Configured models refuse `container.id`**, with or without skills, because
  containers belong to the Gateway's provider account. Every call starts a
  fresh container, so continuing a `pause_turn` or reusing a container across
  turns needs your own key. The response still reports
  `providerMetadata.anthropic.container`.
- **Your own key** allows any bounded skills, including custom ones, and a
  `container.id` of at most 128 bytes. Skills and containers belong to one
  Anthropic account, so a later account in your list fails at the provider.

Files that skills create, such as a `.pptx`, are returned as `file_id`s in the
code-execution result. They stay in the provider account; the Gateway has no
download path for them.

## Continue conversations with provider metadata

Models can return data they need on later calls, such as Claude thinking
signatures or OpenAI encrypted reasoning. Keep that metadata with its content
when you send the next request; history rebuilt from text alone loses it.

[Agent loops](../guides/agent-loops.md) manage this for you. If you build
messages yourself, keep earlier tool calls and results, including
provider-executed calls. With fallback, choose models that understand each
other's history; the Gateway does not translate metadata between providers.

### Preserve custom content

Some providers return content without a standard type, such as OpenAI
compaction items. It arrives as custom content with a `kind`, such as
`openai.compaction`, and provider metadata. Send these parts back in the
history, with the metadata as their provider options, so the provider can
continue the conversation. Other providers ignore custom content they don't
recognize, so it is safe with fallback. If no model can accept custom content
in a tool result, the call fails with an invalid request error.

## Receive generated files

When a model generates files, the Gateway returns them in generated and
streamed responses. The SDK downloads files that arrive as URLs; the Gateway
does not. Once a model
has returned a file, the Gateway does not fall back for that call.

## Native response values

Use returned sources and text citations to display references, and warnings to
identify unsupported settings. See the [source guide](../../ai-gateway/docs/sources.md) for citation
handling. Keep sensitive warning text and response details out of public logs.

The Go client ignores additive fields that do not belong to the selected
content, event or warning type. It still reports a protocol error if a required
field is malformed or a type is unsupported. Provider metadata and raw usage
remain available without enabling raw stream chunks.

One stream can carry several `response-metadata` and `finish` events when the
provider returns several messages or responses in one call. The stream ends
when the provider closes it, not at the first `finish`.

Response IDs and model names come from the provider and can differ from the
model you selected. Use them to diagnose a call, not to pick the next model.
Some providers leave them out. With `GenerateText` and `StreamText`, read them
from the response metadata after the call. With `model.DoGenerate`, they are in
`Response.Body`. Treat response details as sensitive.

## Inspect execution overviews and failures

Calls return a `gateway.execution` entry in the provider metadata of the
result or each stream finish. It names the model you selected and lists each
attempt in order, with its provider, model, outcome and, for a failure, the
provider's error message, type, code and status. In Go, read it from
`ProviderMetadata`; in TypeScript, from `providerMetadata`. Each call has its
own overview, so retries and tool loop steps start new ones.

When Anthropic [server-side fallback](#use-anthropic-server-side-fallback)
moved the response to another model, the selected attempt also has
`servedModelId`, the model that answered; `modelId` stays the model the
Gateway called. A stream reports the latest such model in each finish and
error. `gateway.routing` does not report it. For Foundry, ProviderWire keeps
native fallback markers as custom content and, when requested, raw stream
events, but never derives `servedModelId` from them. The Messages and Chat
Completions response subsets are unchanged.

For configured models, the overview also has the resolved `canonicalModelId`
and each attempt's `providerInstance`. For calls with your own key,
`requestedModelId` is the `provider/model` you sent, there is no
`canonicalModelId` or `providerInstance`, and the attempts follow the order of
your accounts. An account that failed before a later one answered keeps its
own error summary. The overview has no account or key field; use the
attempt's position to match it to your list. A provider's error text can still
repeat your key, as described below.

Next to it, `gateway.routing` groups the same attempts by model, using field
names from the Vercel AI Gateway: `originalModelId`, `canonicalSlug` for
configured models, `resolvedProvider` (the first provider tried),
`finalProvider` (the one that answered, absent when none did), and
`modelAttempts`. Each model attempt has its `modelId` as you sent it, a
`success` flag and its `providerAttempts`, each with a `provider`, a `success`
flag and, for a failure, the provider's `statusCode`. Models the call never
reached are not listed. Unlike Vercel's, it has no timings, costs, credential
types or providers that were not tried.

Errors carry the same information:

- An HTTP error has it in `providerMetadata` in the error body. In Go, read
  `*provider.APICallError.Data`.
- A stream error has `error.data.providerMetadata` and, when available, the
  provider's error in `error.data.nativeError`. In Go, read the part's
  `APICallError.Data`. The stream's later parts remain readable.

Overviews are best-effort: a missing overview does not mean no provider was
tried. A call the Gateway rejects before trying any account, such as one with
missing or malformed `gateway.byok` credentials, unsupported options or
invalid routing controls, has no overview. A selected attempt, or a provider
attempt with `success`, means the provider started answering, not that the
stream completed.

The Gateway replaces its own configured provider keys with `[REDACTED]` in
error summaries. It does not change your own provider key if a provider repeats
it in an error, or any other content. Treat these details as sensitive, and
choose deliberately which ones your frontend shows.

## Bound work and handle errors

Set a deadline on each call's context, and cancel it when nobody reads the
stream anymore. See [Production practices](../best-practices/production.md).

Use `errors.Is` to detect cancellation and deadlines. Use `errors.As` with
`*grafana.GatewayError` for the Gateway's error category and code, or with
`*provider.APICallError` to check whether a call can be retried. The client
does not retry on its own; configure retries in your application.

A stream error part whose `APICallError` has `StatusCode` 0 and the message
`provider stream error` means the provider reported an error inside its stream.
It is not retryable: `IsRetryable` is false, so the root `fallback` package with
`WithBufferedStream` does not fall back on it. Later parts of the same stream
remain readable, and the stream can end right after the error without a finish
part.

The Gateway limits provider response sizes and stream idle time, and Grafana
limits request size and duration, so the client has no size limits to
configure. To bound a call yourself, use the
context deadline above, and your own `http.Client` for transport-level limits
such as timeouts.

When the Gateway tries several candidates, the error reports the failure that
ended the call: a cancellation or deadline of the call wins, otherwise the most
recent candidate failure that is not a refusal decides. A refusal is a
candidate that cannot take the request, such as a model whose skills policy
does not list a requested skill. The error is invalid request only when every
candidate refused. This applies to configured fallback, routed calls and your
own keys alike; keep the skills policies of models you combine consistent.

The Go client classifies registered Gateway errors by status, type and code.
An error may omit `param` or supply an opaque value without changing that
classification. Unrecognized combinations return a local protocol error.
`APICallError.Data` retains the complete registered HTTP error document or the
supplied `error.data` of a committed stream error. `ResponseBody` is set for
registered HTTP errors only. These fields can contain provider details; keep
them out of public logs.

## Reference

- [Grafana provider](https://pkg.go.dev/github.com/grafana/ai-sdk/providers/grafana)
- [Gateway authentication](../guides/gateway-authentication.md)
- [Generate text from Go](../getting-started/backend-only.md)
- [Security practices](../best-practices/security.md)

---

← [Choose a provider](overview.md) · [Docs index](../README.md) · [Fallback and registry →](../guides/fallback-and-registry.md)
