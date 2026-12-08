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
| A coding agent on a developer's machine | A [coding-agent key](#issue-a-key-for-a-coding-agent), a service account token the developer creates for themselves | The stored catalogs the developer can already call |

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

## Issue a key for a coding agent

A coding agent, such as Claude Code, sends a static bearer token to a stored
catalog. A coding-agent key is a Grafana service account token that a
signed-in user creates for themselves, with no administrator involved. The
Gateway issues it, and the key holds no Grafana permission beyond calling
catalogs and opening the Gateway app.

Who can create keys: a signed-in user who can already call stored catalogs,
which means the `aigateway:modelinvoker` role, bound to Editor and Admin.
Grafana checks that permission, the same one catalog calls need, before the
request reaches the Gateway. The Gateway then accepts users only. It refuses
service accounts, including the keys it issues, anonymous viewers and services.

### What a key is

For each user, the Gateway keeps one service account named
`coding-agent-<user UID>`. A key is not tied to an agent: the same key works for
Claude Code, OpenCode, Pi, Codex or any other client that sends a bearer token.
The Gateway does not bind a key to an agent, and it cannot authenticate which
agent uses one. The account has the basic role None and exactly two roles:
`aigateway:modelinvoker`, and a Gateway-only role that holds the app access
permission for the Gateway plugin, which every call to the plugin needs.
Before it changes the account's roles or creates a token, the Gateway checks the
account's name, basic role, enabled state and roles, and refuses one an
administrator changed, including one that holds a role other than those two. It
adds a missing role of the two and never removes a role.

A key can call the catalogs that the invoker role covers, and read the catalog
objects themselves, without their provider keys. Grafana refuses it on catalog
writes and on every API that needs a permission it does not hold. Because the
app access permission opens the whole Gateway app, a key can also reach what any
caller with app access reaches: the [namespace routes](#use-the-configured-models-in-self-hosted-grafana),
which in `self-hosted` mode use the configured models, the app's settings
reads, and the endpoints open to every signed-in identity, such as reading its
own profile. An Editor reaches the same. If you removed app access from the
Editor role to restrict the Gateway, a key reaches it the same way. Each token
is a separate key, so a user can create one for each machine or agent they want
to tell apart by creation time and last use, and revoke one. Usage shows under
the user's account name.

### Create, list and revoke keys

The routes are under your Gateway URL. The Gateway answers JSON and marks every
response `no-store`.

| Route | Purpose |
|---|---|
| `POST .../coding-agent-keys` | Create a key. The body is an optional JSON object with an optional `expiresInDays`, a whole number from 1 to 365. Without it the key does not expire. The `201` response carries the token in `key`, once, with the key's `id`, `createdAt`, `lastUsedAt` (always `null`), `expiresAt` and `expired`, and the `serviceAccount`. |
| `GET .../coding-agent-keys` | List your own keys, newest first: `id`, `createdAt`, `lastUsedAt` where Grafana reports it, `expiresAt` and `expired`. The response also gives the `limits` and says in `creation` whether keys can be created and, if not, `reason`. |
| `DELETE .../coding-agent-keys/{id}` | Revoke one of your keys, by the `id` from the list. `204` on success, `404` for any other ID, `400` for an ID that is not a positive number. |

```json
{ "expiresInDays": 90 }
```

Send the create request with the content type `application/json`, and either an
empty body or one JSON object; any other body gets `400` and any other content
type gets `415`.

Grafana updates a token's last use at most every five minutes. The Gateway
never stores a token, so a lost key cannot be shown again: revoke it and create
another.

Limits, which the Gateway enforces for each user:

| Limit | Value | Answer when exceeded |
|---|---|---|
| Live keys for one user | 10; expired and revoked keys do not count | `409` `key_limit` |
| Expiry | 1 to 365 days, or none | `400` `invalid_request` |

The Gateway checks the key cap before it creates a key, so keys created at the
same moment can exceed it briefly. The Gateway does not limit how often a user
creates keys; the cap bounds how many they hold.

If your Grafana limits how long tokens may live (`api_key_max_seconds_to_live`
or `[service_accounts] token_expiration_day_limit`), Grafana may refuse a key
without an expiry or with a long one. The Gateway then answers `400`
`expiry_refused` with Grafana's message and creates nothing. Grafana words one
of these refusals, an expiry beyond `token_expiration_day_limit`, as plain text
that the Gateway cannot read as a refusal, so it answers `502`
`grafana_unavailable`; choose a shorter expiry.

### Keys outlive their owner's access

Grafana does not link a service account to the user who made it, so a key keeps
working after its owner leaves or loses the invoker role. To offboard a user,
an administrator deletes their `coding-agent-<user UID>` service account in
Grafana, which deletes their keys. Users can also revoke keys they no longer
use, and choose an expiry when they create one. The Gateway does not check an
owner on each request.

### Set it up

Self-hosted Grafana needs Grafana Enterprise, whose API can assign roles to
service accounts, and the managed service accounts that give the plugin its own
credential:

```ini
[feature_toggles]
externalServiceAccounts = true

[auth]
managed_service_accounts_enabled = true
```

Restart Grafana. It then creates the plugin's service account, with the
permissions the plugin declares in its `plugin.json`, and gives the plugin that
account's token and Grafana's `root_url`. If the plugin cannot reach Grafana at
its `root_url`, set `grafana_api_url` in `[plugin.grafana-aigateway-app]` to a
URL it can reach.

Grafana Cloud issues keys only after an operator turns them on, because the
Gateway there is one shared process and needs an access policy, and the key
routes need an API URL that reaches each stack's Grafana. Set
`grafana_api_url` to that URL, which must route by stack, and give the
Gateway's access policy the permissions below. The Gateway exchanges the
policy's token for each stack, for the `grafana` audience, and sends it in the
`X-Access-Token` header.

| Action | Scope |
|---|---|
| `serviceaccounts:create` | |
| `serviceaccounts:read`, `serviceaccounts:write` | `serviceaccounts:*` |
| `users.roles:read` | `users:*` |
| `users.roles:add` | `permissions:type:delegate` |
| `plugins.app:access` | `plugins:id:grafana-aigateway-app` |
| `aigateway.ext.grafana.app/modelcatalogs:get`, and the same action on `modelcatalogs/chat-completions`, `modelcatalogs/config`, `modelcatalogs/language-model` and `modelcatalogs/messages` | |

These are the permissions the plugin declares for its managed service account
in `plugin.json`. Key issuance on Grafana Cloud is in preview: how Grafana Cloud
carries these scoped permissions in an exchanged token, whether the URL routes
by stack, and the UIDs of the two roles there have not been verified yet.

Where keys are unsupported, the create route answers `501` with the type
`unsupported` and a `reason`, the list route reports `creation` as unavailable
for that reason, and nothing is created:

| Reason | Meaning |
|---|---|
| `not_configured` | The Gateway has no Grafana credentials for keys: the managed service account is not enabled, or Cloud issuance is not configured. |
| `no_role_assignment` | Grafana answered that it has no API to assign roles to service accounts, as in Grafana OSS. A wrong `grafana_api_url` that answers `404` shows the same reason. |
| `namespace_not_served` | Reported by the list route only: the credentials serve another organization or stack. Create and revoke answer `403` `forbidden` for that namespace. |

Create a service account with the Editor role and a token in Grafana by hand,
and use that token as the key. It has the access of any Editor, which is much
more than the catalogs, so give it to a person or process you trust.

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
| `403 Forbidden` from Grafana | The token does not belong to the stack in the URL. On namespace routes, the caller may lack `plugins.app:access` on `plugins:id:grafana-aigateway-app`, or the app's manifest may not [declare the namespace routes](#call-from-an-app-platform-app). On catalog routes, check the [catalog's subresource permissions](#call-a-stored-stack-catalog). |
| `403` Gateway permission error on a Grafana Cloud namespace route | A service calls as itself and is not [allowed](#get-your-service-allowed-in-grafana-cloud) yet. |
| `403` Gateway permission error on a self-hosted namespace route | A service or app calls without a user or service account. Call on behalf of a user instead. |
| `400` reserved provider option namespace | You sent your own provider key to a self-hosted Gateway. |
| Request ends after 60 seconds | Grafana limits how long a request can run, including a streamed response. |
| `501` `unsupported` on a key route | Keys cannot be created here; see the [reasons](#set-it-up). |
| `403` `forbidden` on a key route | The caller is not a signed-in user, or the namespace is not the organization or stack the Gateway's credentials serve. |
| `409` `key_limit` or `account_unusable` | The user holds the most live keys, or the user's service account cannot be used: an administrator changed or disabled it or gave it another role, or Grafana refused its name because another account has the same login once lowercased. The Gateway does not touch such an account. |
| `502` `grafana_denied` on a key route | Grafana refused the Gateway's own service account. Check the permissions its plugin declares. |
| `502` `grafana_unavailable` on a key route | Grafana could not complete the request: it did not answer, answered with something that is not a Grafana JSON document (a wrong `grafana_api_url` or a proxy's page), or refused an expiry beyond `token_expiration_day_limit` in plain text. |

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
