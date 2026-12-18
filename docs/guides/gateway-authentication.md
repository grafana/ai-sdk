# Authenticate to Grafana AI Gateway

Grafana AI Gateway is a Grafana app. Your application calls it through your
Grafana instance, with a Grafana credential. Which credential you use, and which
models you get, depends on where Grafana runs:

| You are | Credential | You get |
|---|---|---|
| An application on self-hosted Grafana | Grafana service account token | The models your administrator configured |
| An application on Grafana Cloud | Grafana service account token | Any model from your own provider account (bring your own key) |
| A Grafana service in Grafana Cloud | Cloud access policy token | The models Grafana configured for your service |
| An App Platform app (plugin backend) | The token exchange Grafana gives your backend | Self-hosted: the configured models, on behalf of a user. Grafana Cloud: the configured models once your app is allowed; until then, your own provider key on behalf of a user |

Keep credentials on your application server. Never include them in browser
code.

## Find your Gateway URL

Open **AI Gateway** in your Grafana instance. The overview page shows
the Gateway URL for your stack, the URL of each stored model catalog, and a
quick start you can copy. The Gateway URL has this form:

```text
https://<your-grafana>/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/<namespace>
```

The namespace is `stacks-<stack ID>` in Grafana Cloud and usually `default` in
self-hosted Grafana.

The base URL you give the client depends on its credential:

| Client | Base URL |
|---|---|
| Service account token or your own access token | The whole Gateway URL, including `/namespaces/<namespace>` |
| Token exchange (`NewWithTokenExchange`) | The Gateway API root, without the namespace: `https://<your-grafana>/apis/aigateway.ext.grafana.app/v1alpha1` |

A token-exchange client adds the namespace of each call itself, so it can call
several stacks. It refuses a base URL that includes `/namespaces/`.

## Use the configured models in self-hosted Grafana

1. [Create a service account](https://grafana.com/docs/grafana/latest/administration/service-accounts/)
   for your application, and add a token to it.
2. Store the token in your server's secret store.
3. Create a client with the token and your Gateway URL:

```go
client, err := grafana.NewWithServiceAccountToken(grafana.ServiceAccountConfig{
	Token:   os.Getenv("GRAFANA_SERVICE_ACCOUNT_TOKEN"),
	BaseURL: "https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default",
})
if err != nil {
	return err
}
models, err := client.ListModels(ctx)
```

From a server-side TypeScript application, pass the token as the Vercel
client's API key:

```ts
import { createGateway } from '@ai-sdk/gateway';

const gateway = createGateway({
  baseURL: 'https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default',
  apiKey: process.env.GRAFANA_SERVICE_ACCOUNT_TOKEN,
});
const { models } = await gateway.getAvailableModels();
```

Each service account is a separate caller, so create one per application or
person you want to tell apart. Your administrator decides which Grafana roles
can use the app. If the Gateway is not available yet, ask them to set it up as
described in the [Gateway guide](../../ai-gateway/README.md#install).

In self-hosted Grafana, the Gateway uses only the provider accounts your
administrator configured, and refuses requests that bring their own provider
keys.

## Use Claude on Vertex AI in the operator catalog

Keep the same public model ID or alias when switching from a direct Anthropic
account to Vertex. For example, add this to the operator model catalog:

```yaml
providers:
  claude-vertex:
    type: vertex
    project: example-inference-project
    location: us-east5
    auth: service-account
    serviceAccountKeyEnv: GF_PLUGIN_VERTEX_KEY
models:
  assistant-main:
    name: Assistant
    aliases: [assistant]
    primary: {provider: claude-vertex, publisher: anthropic, model: claude-sonnet-4-6}
```

Every primary or fallback that names a Vertex connection must set
`publisher: anthropic` and a bare Claude model ID. Set the publisher on the
model target, not the connection. No other publisher is supported. The
routing slug remains `vertex` for `gateway.order` and `gateway.only`.

Load the Google service-account key JSON into the named environment variable
from your deployment's secret store. Do not put the JSON in the catalog.
The key's token URI must be absent or `https://oauth2.googleapis.com/token`.
A missing or invalid key fails startup; it never switches accounts.

To use the deployment's Google Application Default Credentials (ADC), set
`auth: deployment-identity` and remove `serviceAccountKeyEnv`. Configure ADC
on the plugin deployment, for example via workload identity, and grant that
identity the required access to the project and model. An explicitly configured
deployment quota project is part of that deployment configuration; callers
cannot choose it. Choose a location where your model is available. Vertex uses
built-in Google HTTPS endpoints; there is no `baseURL` override. Local startup
validation does not prove that the account can invoke the model.

An authorized configured-account client can discover and invoke `assistant`
without Google credentials. Discovery identifies the route and its configured
candidates, not the account settings or which candidate answered. Each Vertex
candidate includes a separate publisher field; its provider model ID remains
the bare model ID. Vertex can
be a primary or a Gateway fallback. The ProviderWire, Anthropic Messages and
OpenAI Chat Completions routes retain their existing subsets. With ProviderWire,
send supported Anthropic options under `providerOptions.anthropic`; the Go
adapter does not consume the TypeScript Vertex overrides or `vertex.labels`.
Anthropic server-side fallbacks and skills policies cannot be enabled on the
Vertex candidate. Native JSON output still depends on the model and Google
Cloud organization policy. The SDK caches Google tokens per constructed
model; an alias reuses its model, but different models under the same named
instance need not share a token exchange. A caller stops waiting for a token
at cancellation or its deadline. If a deployment credential source takes
longer to return, that model keeps its single refresh in flight and can
remain unavailable until the source returns. The caller leaving does not
cancel token retrieval for other callers.

This is operator-catalog configuration, not a saved catalog provider or a
request-scoped BYOK account. Neither of those account sources can borrow the
operator's Vertex credentials or deployment identity.

## Bring your own provider key in Grafana Cloud

Any user of your stack can call the Gateway with a service account token, and
no extra role is needed. You supply your own provider key with every request,
so the Gateway uses your provider account and the models it offers.

Create the client the same way as in self-hosted Grafana, with your stack's
Gateway URL:

```go
client, err := grafana.NewWithServiceAccountToken(grafana.ServiceAccountConfig{
	Token:   os.Getenv("GRAFANA_SERVICE_ACCOUNT_TOKEN"),
	BaseURL: "https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123",
})
```

Then select a model by provider and name, such as `openai/gpt-5`, and send your
key with the request. See
[Use your own provider credentials](../providers/grafana-gateway.md#use-your-own-provider-credentials)
for Go and TypeScript examples.

Model listing is not available in this mode, because your provider account
decides which models exist.

Anthropic agent skills, including your custom skills, and `container.id` work
with your own key, because they belong to your account; see
[Anthropic agent skills](../providers/grafana-gateway.md#anthropic-agent-skills).
A custom skill or container exists in one Anthropic account, so if you list
several accounts, a later account's attempt fails at the provider.

## Call from a Grafana service in Grafana Cloud

Grafana services use the configured models with a Cloud access policy token.
Once your service is [allowed](#get-your-service-allowed-in-grafana-cloud),
create a client that exchanges your token for one the Gateway accepts. You
need:

- **Access policy token**: your service's Cloud access policy token. Its
  access policy must allow the audience `aigateway.ext.grafana.app`, the
  Gateway's API group.
- **Token exchange URL**: the token exchange endpoint your service uses for
  Grafana Cloud.
- **Gateway API root**: `https://<your-grafana>/apis/aigateway.ext.grafana.app/v1alpha1`,
  [without the namespace](#find-your-gateway-url).
- **Stack namespace**: `stacks-<stack ID>` of the stack you call.
- **Trusted certificate authority**, when your service calls Grafana inside
  its network: an HTTP client that trusts the certificate authority that signs
  Grafana's certificate. The client uses it for the token exchange too.

```go
client, err := grafana.NewWithTokenExchange(grafana.TokenExchangeConfig{
	CAPToken:         os.Getenv("GRAFANA_CAP_TOKEN"),
	TokenExchangeURL: tokenExchangeURL,
	Namespace:        "stacks-123",
	Audience:         "aigateway.ext.grafana.app",
	BaseURL:          "https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1",
	HTTPClient:       httpClient,
})
```

With `Namespace` set, every call goes to that stack. The client renews
exchanged tokens before they expire; you rotate the access policy token itself.
Model aliases, discovery and fallback work as described in the
[provider guide](../providers/grafana-gateway.md).

`grafana` is also accepted as the audience, but a token for `grafana` works
with every Grafana API; the API group limits it to the Gateway.

An exchange with a system access policy needs the `X-Org-ID` and `X-Realms`
headers. `NewWithTokenExchange` sends them for you. If you exchange tokens with
your own code and pass the result to `NewWithAccessToken`, your exchange
request must add them.

### Call several stacks

A service that serves several stacks uses one client for all of them. Leave
`Namespace` empty and select the stack of each call in its context:

```go
client, err := grafana.NewWithTokenExchange(grafana.TokenExchangeConfig{
	CAPToken:         os.Getenv("GRAFANA_CAP_TOKEN"),
	TokenExchangeURL: tokenExchangeURL,
	Audience:         "aigateway.ext.grafana.app",
	BaseURL:          "https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1",
})
if err != nil {
	return err
}
model, err := client.LanguageModel("grafana/assistant")
if err != nil {
	return err
}
ctx = grafana.WithNamespace(ctx, stackNamespace)
result, err := aisdk.GenerateText(ctx, model, aisdk.WithModelMessages(provider.UserText("Summarize this incident.")))
```

The client exchanges and caches a token per stack, and never sends one stack's
token to another. A call fails before it is sent when it has no namespace, or
when its namespace differs from a `Namespace` you configured. Service account
and access token clients belong to one stack and refuse a call namespace.

If your access policy can exchange tokens for every stack, set `Namespace` to
`*`: the client then exchanges one token for all stacks, and each call still
selects the stack it goes to. Calls on behalf of a user need a token for their
own stack, so they are refused with `*`.

This flow needs the Go client. The Vercel client cannot exchange tokens.

### Call on behalf of a user

When a request is made for a user, pass their token in the call context, with
the namespace of their stack if the client serves several. Use
the user's Grafana ID token, or the access token your plugin received for them
(see [Call from an App Platform app](#call-from-an-app-platform-app)):

```go
ctx = grafana.WithOnBehalfOf(ctx, userToken)
result, err := aisdk.GenerateText(ctx, model, aisdk.WithModelMessages(provider.UserText("Summarize this incident.")))
```

On namespace routes, the call still uses your service's models. To select a
stack's models instead, [call a stored stack catalog](#call-a-stored-stack-catalog).

## Call from an App Platform app

An App Platform app, a Grafana app plugin with a backend, calls the Gateway
through Grafana. It can call as itself, or on behalf of the user whose request
it is serving.

For the namespace routes, declare these permissions in your app manifest:

```cue
extraPermissions: accessKinds: [
	{group: "aigateway.ext.grafana.app", resource: "language-model", actions: ["create"]},
	{group: "aigateway.ext.grafana.app", resource: "config", actions: ["get"]},
]
```

`language-model` serves model calls and `config` serves model listing; Grafana
checks listing as `get`, so a `list` action grants nothing.

Create the client from the token exchange that Grafana gives your backend in
`GF_API_ACCESS_CAP_TOKEN` and `GF_API_ACCESS_TOKEN_EXCHANGE_URL`, the same
credentials the app SDK uses. Grafana's API is at `GF_API_ACCESS_ROUTER_URL`:

```go
client, err := grafana.NewWithTokenExchange(grafana.TokenExchangeConfig{
	CAPToken:         os.Getenv("GF_API_ACCESS_CAP_TOKEN"),
	TokenExchangeURL: os.Getenv("GF_API_ACCESS_TOKEN_EXCHANGE_URL"),
	Audience:         "grafana",
	BaseURL:          os.Getenv("GF_API_ACCESS_ROUTER_URL") + "/apis/aigateway.ext.grafana.app/v1alpha1",
})
```

Select the namespace of each call with `grafana.WithNamespace`, such as the
namespace of the request you are serving, as described in
[Call several stacks](#call-several-stacks). In self-hosted Grafana, set
`Audience` to `grafana`, the audience Grafana's API accepts. In Grafana Cloud,
set it to the Gateway's API group, `aigateway.ext.grafana.app`; your app's
access policy must allow that audience.

To call on behalf of the user, pass the access token of the request your
handler is serving, which authlib's `types.AuthInfoFrom` returns, as described in
[Call on behalf of a user](#call-on-behalf-of-a-user):

```go
info, ok := types.AuthInfoFrom(ctx)
if !ok {
	return errors.New("no caller")
}
ctx = grafana.WithNamespace(ctx, namespace)
ctx = grafana.WithOnBehalfOf(ctx, info.GetAccessToken())
```

What each call gets on namespace routes. For the separate catalog permissions,
see [Call a stored stack catalog](#call-a-stored-stack-catalog).

| Call | Self-hosted Grafana | Grafana Cloud |
|---|---|---|
| As the app | The configured models once your app is [allowed](#allow-your-app-in-self-hosted-grafana); refused before | The configured models once your app is [allowed](#get-your-service-allowed-in-grafana-cloud); refused before |
| On behalf of a user | The configured models | The configured models once your app is allowed; before that, your own provider key |

In both environments, a namespace-route call on behalf of a user also needs
the user to have `plugins.app:access` on `plugins:id:grafana-aigateway-app`.
Grafana's Viewer role has it by default.

### Allow your app in self-hosted Grafana

An app calling as itself, such as from a background job, has no user, so the
Gateway refuses it in self-hosted Grafana until the operator allows it. Grafana
signs each plugin's tokens with the service identity `plugin:<plugin ID>`;
the operator adds that value to `access_internal_services`:

```ini
[plugin.grafana-aigateway-app]
access_mode = self-hosted
access_internal_services = plugin:my-app
```

The allowed app gets the configured models as itself and on behalf of a user.
This needs a Grafana version that signs plugin service identities
([grafana/grafana#139015](https://github.com/grafana/grafana/pull/139015)); with
an older Grafana the entry matches nothing and the app's own calls stay refused.

### Call a stored stack catalog

With a service account or a caller-managed access token, use the full catalog
prefix as the base URL, such as
`https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123/modelcatalogs/team`.

With token exchange, keep the Gateway API root as the base URL. In your app
backend, select the stack, the user's token, and the catalog's `metadata.name`
in the call context. Use that context for both discovery and model calls:

```go
catalogCtx := grafana.WithNamespace(ctx, namespace)
catalogCtx = grafana.WithOnBehalfOf(catalogCtx, info.GetAccessToken())
catalogCtx = grafana.WithCatalog(catalogCtx, "team")

models, err := client.ListModels(catalogCtx)
```

Pass the same context when calling a model ID from that catalog:

```go
model, err := client.LanguageModel(modelID)
if err != nil {
	return err
}
result, err := aisdk.GenerateText(catalogCtx, model,
	aisdk.WithModelMessages(provider.UserText("Summarize this incident.")),
)
```

Use the same context for `aisdk.StreamText`. If the client already has the
stack's concrete namespace configured, you can omit `WithNamespace`. Calls
on behalf of a user cannot exchange for `*`.

The option selects a route; it does not grant access. The namespace-route
permissions above do not grant access to catalog routes. Grafana checks
`get` access to the catalog's `config` and `language-model` subresources;
the delegated user needs catalog invocation access (`aigateway:modelinvoker`).
See [Call a stored catalog](../../ai-gateway/README.md#call-a-stored-catalog)
for the platform requirements and Grafana Cloud access policy scope.

#### Save a Claude on Vertex account

In the Gateway app, connect **Google Vertex AI**, edit the project or location,
or replace the service-account credential. Opening the model picker reads
the Anthropic publisher listing using the saved account. Suggestions come
from that listing, not a regional allowlist, so they don't confirm availability
at the saved location. You can always enter a Claude model ID with the
Anthropic publisher selected. To set up the project, see [Google's Claude guide](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/partner-models/claude/use-claude).
The project must enable Vertex AI and Claude access, and the service account
needs `aiplatform.endpoints.predict` for inference.

Through the ModelCatalog API, add a named `vertex` provider with the inference
project and location. In its secure
value, send a JSON string containing the service-account email and private
key. For example, these are the relevant fields of a catalog write:

```yaml
spec:
  providers:
    team-vertex: { type: vertex, project: inference-project, location: global }
  models:
    assistant:
      name: Assistant
      primary: { provider: team-vertex, publisher: anthropic, model: claude-sonnet-4-6 }
secure:
  team-vertex:
    create: '{"clientEmail":"<service-account email>","privateKey":"<PEM key>"}'
```

The example uses placeholders. Encode PEM newlines in the JSON string and
send the actual credential only in `secure.team-vertex.create`. Do not send
the full Google credential file or set `credentialFile`, `tokenURI`,
`token_uri`, a custom inference endpoint, or an auth mode. The Gateway uses the named provider's explicit key and Google's
fixed token endpoint; neither the operator account nor deployment identity
can substitute for it. Saving checks the key locally, not Google IAM,
entitlement, quota or billing.

Reads return only the secure value's name. Omit the secure entry to retain
it on an ordinary edit; send a new `create` value to rotate it or when
changing the instance's type into or out of Vertex. New calls use the new
credential. A stream already authorized can finish on the account it started
with. A locally unusable selected credential returns the catalog's fixed
`424`; a rejected token exchange on a single-candidate route returns a safe
upstream `502`.

Put `publisher: anthropic` on every Vertex primary or fallback, not on the
connection. Other publishers aren't supported. Discovery lists the publisher
next to the bare model ID. Public IDs and aliases such as `assistant` still
work. With `serveAllModels: true`, use `team-vertex/anthropic/claude-sonnet-4-6`
for an unlisted model. The form without a publisher isn't accepted. Block an
unlisted selector with `anthropic/claude-sonnet-4-6` on that instance; the block
also matches other spellings that resolve to the same model for that publisher.

**Check health** uses the saved service account to read one Anthropic Model
Garden publisher listing page. This doesn't verify project entitlement,
regional access, quota, or billing. Vertex targets remain `notChecked`.
Saving never exchanges a token. Busy health and inventory requests return
`429` without contacting Google. The picker uses `available-models` to read
the listing within its page and time limits; it does not call a model or
check entitlement.

Discovery preserves configured models. A connection serving unlisted models
can also show a qualified hint when an observed publisher row maps to a
documented Claude ID at the saved location. Eligible qualified selectors work
even if discovery can't list them.

## Manage a coding-agent key

To set up a coding agent and manage your key in Grafana, see
[Connect a coding agent](connect-coding-agents.md). The underlying key API also
lets a signed-in user manage their key directly.

A signed-in user who can invoke a stack catalog can manage their key at
`/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/{namespace}/coding-agent-keys`.
GET shows the creation and last-used times for an unexpired, non-revoked
key. It does not check whether Grafana still lets the key invoke models. POST
returns the new token once; save it securely and send it as the Grafana bearer
token on catalog requests. DELETE revokes the key. Neither mutation takes a
body. The account has basic role None, the model invoker role and access to the
Gateway app. An unexpected assigned role, including a hidden role, blocks key
management. A disabled account blocks rotation but can still show and revoke
its token. The key isn't restricted to one catalog. Namespace inference still
follows the existing policy for service accounts: configured models on
self-hosted Grafana, or request-supplied provider keys on Grafana Cloud.

Rotation revokes the old token before minting the new one. If minting fails,
retry creation; the old token no longer works. Avoid overlapping creates; the
next successful create replaces any tokens they leave behind. Keys don't expire
and losing catalog access doesn't revoke them. For offboarding, an
administrator should find `coding-agent-<user UID>` in Grafana and revoke its
tokens. Administrators can also revoke directly in Grafana if key management
refuses an account because its roles changed. Successful create and revoke
operations are logged without the secret.

### Enable key issuance

On self-hosted Enterprise, enable `externalServiceAccounts` and
`[auth] managed_service_accounts_enabled` so Grafana provides the Gateway its
managed service account. That account only manages keys in the default org.
An instance that requires tokens to expire cannot mint these non-expiring keys.
Grafana OSS cannot assign the required roles and returns `501 unsupported`.
Enterprise without an active license returns `501 unsupported` when the
Gateway checks the service account's roles. If no account exists, viewing
returns no key and revoking does nothing. Where issuance is unavailable, use
a manually provisioned Grafana service account instead.

In Cloud, the Gateway deployment must configure `grafana_com_api_url`
(`GF_PLUGIN_GRAFANA_COM_API_URL`, an HTTPS base URL or an in-cluster HTTP proxy
URL, including `/api`) and `grafana_com_api_token`
(`GF_PLUGIN_GRAFANA_COM_API_TOKEN`, read-only instance lookup credential).
The lookup must return an HTTPS stack URL. The Gateway also needs
`GF_API_ACCESS_TOKEN_EXCHANGE_URL` and `GF_API_ACCESS_CAP_TOKEN` with exchange
audience `grafana`. Without this configuration, key management returns
`501 unsupported`.

The issuer needs unscoped `serviceaccounts:create`, plus
`serviceaccounts:read` and `serviceaccounts:write` scoped to `serviceaccounts:*`,
`roles:read` on `roles:*` to resolve missing roles by name, `users.roles:read`
on `users:*`, and `users.roles:add` with `permissions:type:delegate`. To
delegate the two roles, it also needs all of the model invoker's permissions
and `plugins.app:access` on `plugins:id:grafana-aigateway-app`. The plugin
declares these for its self-hosted identity; the Cloud deployment grants the
equivalent. Neither issuer needs to remove roles or delete service accounts.

## Get your service allowed in Grafana Cloud

In Grafana Cloud, the Gateway gives its configured models only to the services
its owners allow. To be allowed, give the Gateway owners your service identity:
the `serviceIdentity` claim in the access tokens your service gets from its
token exchange. The Gateway matches it exactly, for your own calls and for
calls on behalf of a user.

Until your service is allowed, its own calls are refused with a `403`
permission error, and calls on behalf of a user need
[your own provider key](#bring-your-own-provider-key-in-grafana-cloud).

To check that your service is allowed, list the models as your service:

```go
models, err := client.ListModels(ctx)
```

An allowed service gets the configured models. A service that is not allowed
gets the `403` permission error, or, on behalf of a user, a `400` error saying
that discovery is unsupported with your own key.

## Troubleshoot authentication errors

| Response | Likely cause |
|---|---|
| `401 Unauthorized` | The token is missing, expired or revoked. |
| `403` Gateway `forbidden` error when Grafana allows anonymous sign-in | The token is missing, expired or revoked, so Grafana sends the request as the anonymous user. |
| `403 Forbidden` from Grafana | The token does not belong to the stack in the URL. On namespace routes, the caller may lack `plugins.app:access` on `plugins:id:grafana-aigateway-app`, or the app's manifest may not [declare the namespace routes](#call-from-an-app-platform-app). On catalog routes, check the [catalog's subresource permissions](#call-a-stored-stack-catalog). |
| `403` Gateway permission error on a Grafana Cloud namespace route | A service calls as itself and is not [allowed](#get-your-service-allowed-in-grafana-cloud) yet. |
| `403` Gateway permission error on a self-hosted namespace route | A service or app calls without a user or service account. Call on behalf of a user instead. |
| `400` unsupported gateway control | You sent your own provider key in `providerOptions.gateway.byok` to a Gateway that uses its configured provider accounts, such as a self-hosted Gateway or a stored model catalog, or you sent a control other than `models`, `order` and `only`. The message lists `byok` as supported, but only Gateways that accept request credentials take it. |
| `429 Too Many Requests` from Grafana with `received message larger than max` | The request body is over Grafana's 16 MiB limit. Retrying sends the same body, so make it smaller. |
| Request ends after 60 seconds | Older Grafana versions apply a 60-second route timeout even to streams. On Grafana 13.4+, the [eight inference operations](../../ai-gateway/README.md#request-duration) can run longer in either mode, up to the Gateway's `inference_request_budget`. Check for shorter client or proxy limits; a Grafana or proxy restart can also interrupt the request. |

Grafana answers some of these before the request reaches the Gateway, in its own
error format rather than a Gateway error. The Go client reports them as
protocol errors with the HTTP status.

## Keep credentials out of logs

Requests that bring their own provider key carry that key, and the request
details your client returns can contain it. Do not log request bodies or
provider options, and do not send them to browsers.

Start with metadata-only logging. If you capture content, configure
[structured logging redaction](../middleware/structured-logging.md) and review
what your application and exporters collect. Redaction does not remove a key
that a provider echoes in its response or error text, so treat diagnostics as
sensitive. See
[Inspect execution overviews and failures](../providers/grafana-gateway.md#inspect-execution-overviews-and-failures)
for what clients can inspect.

---

← [Call Grafana AI Gateway from Go](../providers/grafana-gateway.md) · [Docs index](../README.md) · [Production checklist →](../best-practices/production.md)
