# Grafana AI Gateway

Grafana AI Gateway is a Grafana app that gives your applications one API for
models from Anthropic, Amazon Bedrock Converse and Mantle, Microsoft Foundry,
OpenAI and OpenAI-compatible providers. You publish models under stable names,
with aliases and fallbacks, and keep provider keys
in Grafana's configuration. Applications call the Gateway through your Grafana
instance with a Grafana credential, using the
[Go client](../docs/providers/grafana-gateway.md) or the Vercel AI SDK Gateway
client.

## Requirements

- Grafana 13.3 or later. Calling a stored catalog also needs Grafana to run the
  access checks that the catalog routes declare; the end-to-end tests verify
  this on Grafana's nightly image.
- The `appplugins.loadAppManifest`, `appplugins.registerAPIServer` and
  `grafana.useRouterMiddleware` feature toggles. The last one is experimental.
- For self-hosted Grafana, build the plugin from this repository and allow it
  as an unsigned plugin.

## Install

1. From the repository root, build the plugin with
   `mise run build-ai-gateway-plugin`, then copy `ai-gateway/dist/` to
   `grafana-aigateway-app` in your Grafana plugins directory.
2. Add the plugin to your Grafana configuration:

   ```ini
   [feature_toggles]
   appplugins.loadAppManifest = true
   appplugins.registerAPIServer = true
   grafana.useRouterMiddleware = true

   [plugins]
   allow_loading_unsigned_plugins = grafana-aigateway-app

   [plugin.grafana-aigateway-app]
   model_catalog = $__file{/etc/grafana/aigateway/models.yaml}
   access_mode = self-hosted
   anthropic_api_key = $__file{/run/secrets/anthropic-api-key}
   ```

3. Create the model catalog file that `model_catalog` reads, as described in
   the next section.
4. Restart Grafana and enable **AI Gateway** under
   **Administration > Plugins and data > Plugins**.

The app's overview page shows the Gateway URL that applications use, and the
URL of each stored model catalog.

## Configure models

The model catalog is a YAML file with the provider accounts the Gateway can
use and the models it offers:

```yaml
providers:
  anthropic:
    type: anthropic
    apiKeyEnv: GF_PLUGIN_ANTHROPIC_API_KEY
  openai:
    type: openai
    apiKeyEnv: GF_PLUGIN_OPENAI_API_KEY
models:
  balanced:
    name: Balanced
    description: General-purpose model
    aliases: [default]
    primary:
      provider: anthropic
      model: claude-sonnet-4-6
    fallback:
      - provider: openai
        model: gpt-5
```

`anthropic`, `openai` and `openai-compatible` providers require `apiKeyEnv`.
An `openai-compatible` provider also needs `baseURL`; the other API-key types
use it to replace the provider's default endpoint. For a `vertex` provider, see
[Use Claude on Vertex AI in the operator catalog](../docs/guides/gateway-authentication.md#use-claude-on-vertex-ai-in-the-operator-catalog). Set
`supportsStructuredOutputs: true` on an `openai-compatible` provider to send
schema requests as JSON-schema response formats instead of JSON mode. It
defaults to `false`, and setting it to `true` on other types fails at startup.
Only enable it for backends you have verified support JSON-schema outputs.

Set `useMaxCompletionTokens: true` on a compatible provider that expects its
output budget in `max_completion_tokens`. The default field is `max_tokens`.

Each model needs a `name` and a `primary` provider and model. Applications
select it by its ID, such as `balanced`, or by one of its `aliases`. When the
primary model fails before it starts answering, the Gateway tries the
`fallback` models in order.

### Serve every model of an operator provider

Set `serveAllModels: true` on an `anthropic`, `openai`, or
`openai-compatible` provider to serve its unlisted models. Vertex providers
remain listed-only: startup rejects the opt-in, but still checks their
blocklists against listed targets. Bedrock Converse and Mantle are listed-only
and reject both serving settings. For example:

```yaml
providers:
  team-openai:
    type: openai
    apiKeyEnv: GF_PLUGIN_OPENAI_API_KEY
    serveAllModels: true
    modelBlocklist: [gpt-example]
models: {}
```

The Gateway checks listed IDs and aliases first. On a miss it splits
`<provider-instance>/<model-id>` at the first slash, so a call to
`team-openai/org/new-model` uses the server-held account for `team-openai` and
sends `org/new-model` to that provider as-is. Instance names for opted-in
providers cannot contain slashes. Unlisted models do not inherit fallbacks or
Anthropic skills and server fallback permissions from listed models; callers
can still add eligible models explicitly with `gateway.models`.

Without the switch, a provider serves only its listed models. Omitting
`modelBlocklist` or setting it to `[]` blocks nothing. List up to 128 distinct,
case-sensitive backend IDs, not aliases or globs. Listed IDs, aliases,
blocklist entries, and both parts of unlisted lookup (the full selector and
its backend ID) use the same format: 1–320 ASCII bytes, starting with a letter
or digit, then letters, digits, `.`, `_`, `:`, `/`, `@`, `+`, or `-`.
A blocked or invalid unlisted selector returns model not found without a
provider call.

Include a `models` map; it can be empty only when at least one provider opts
in. Even when the switch is off, startup refuses a blocked ID used by a
primary, Gateway fallback, or `serverFallbacks.models` on the same instance.
With a nonempty blocklist, it also refuses `serverFallbacks.allowDefault: true`
because Anthropic chooses the model. Provider-hosted tool options are not
covered by the blocklist.

Authorized `/config` requests return listed models and any eligible IDs from a
bounded provider inventory. Inventory is best effort and cached for 30 seconds;
a model does not have to appear in discovery to be callable.

### Configure an operator Bedrock model

Operator Bedrock Converse routes use the deployment's AWS workload credentials.
See [Bedrock configuration and IAM prerequisites](../docs/providers/grafana-gateway.md#configure-an-operator-bedrock-model).
Saved stack catalogs instead use their own [saved Bedrock credentials](docs/model-catalog.md#save-a-bedrock-provider-through-the-resource-api).

### Configure an operator Bedrock Mantle model

Use `type: bedrock-mantle` with a `region` on each named instance and list the
Mantle model IDs it serves. The plugin signs Responses requests with its AWS
workload credentials. Mantle is operator-only: no BYOK, saved catalogs, bearer
keys, custom endpoints or unlisted selection. It works through ProviderWire V4
and both existing native protocol subsets; the Gateway does not expose a
Responses endpoint. See [Mantle configuration and IAM prerequisites](../docs/providers/grafana-gateway.md#configure-an-operator-bedrock-mantle-model).

### Configure Claude on Microsoft Foundry

Add a named `azure-foundry` instance with an HTTPS `baseURL` and an
`apiKeyEnv` reference. Listed primary or fallback targets specify both the
canonical Claude `model` and its Foundry `deployment` name. See
[Foundry configuration and limits](../docs/providers/grafana-gateway.md#configure-claude-on-microsoft-foundry).
Foundry is operator-only and API-key-only; it does not support unlisted
models, Entra identity, request BYOK, or saved stack catalogs.

### Allow Anthropic server-side fallbacks

Applications can ask Anthropic to retry a refused turn on another model with
`providerOptions.anthropic.fallbacks`. The Gateway refuses that request unless
the candidate that would send it allows it with `serverFallbacks`:

```yaml
    primary:
      provider: anthropic
      model: claude-opus-5
      serverFallbacks:
        models: [claude-opus-4-8]
        allowDefault: true
```

`models` lists the fallback models an explicit chain may name; each may appear
once in a request and must match exactly. `allowDefault: true` also allows
`"default"`, which lets Anthropic choose the model, and its cost. The policy
applies only to the `primary` or `fallback` entry that declares it, only
`anthropic` providers accept it, and it must allow `"default"` or at least one
model. Every entry that names the same provider and backend model must carry
the same policy, in any route, for the reason given for skills below. Requests
that bring their own provider keys are not limited by it.

### Allow Anthropic agent skills

Anthropic agent skills, such as `pptx`, are refused unless the primary or
fallback entry lists them under `skills.allow`. Only `anthropic` providers can
carry a skills policy:

```yaml
models:
  documents:
    name: Documents
    primary:
      provider: anthropic
      model: claude-sonnet-4-6
      skills:
        allow:
          - type: anthropic
            skillId: pptx
          - type: custom
            skillId: skill_01AbCdEf
            versions: ["1759178010641129"]
```

- An `anthropic` skill is provided by Anthropic. A `custom` skill lives in the
  provider account, and listing it shares it with every caller of that model;
  there is no per-tenant scoping.
- Without `versions`, only requests that omit the version are allowed. With
  `versions`, the request must send one of them; `latest` is matched literally.
- Every entry that names the same provider and backend model must carry the
  same policy, in any route, because a call that combines routes tries that
  backend model only once. To use different policies for one backend model,
  declare a second provider with the same `apiKeyEnv`.
- Calls on these models cannot send a `container.id`, with or without skills,
  because containers belong to the provider account. Each call starts a fresh
  container.

Each key of the `[plugin.grafana-aigateway-app]` section reaches the Gateway as
an environment variable named `GF_PLUGIN_<KEY>`, so `anthropic_api_key` becomes
`GF_PLUGIN_ANTHROPIC_API_KEY`. Keep provider keys there and read them from a
file with `$__file{}` or from Grafana's environment with `$__env{}`.

The Gateway reads the catalog from the `model_catalog` setting, never from a
file. `$__file{}` makes Grafana read the file when Grafana starts, so restart
Grafana after you change it. Hosts that configure plugins through the
environment set `GF_PLUGIN_MODEL_CATALOG` to the catalog YAML instead; if their
settings cannot contain newlines, pass the catalog as single-line JSON, which is
also valid YAML. If the file that `$__file{}` names is missing or unreadable,
Grafana itself fails to start.

Set `inference_request_budget` in the plugin section (or
`GF_PLUGIN_INFERENCE_REQUEST_BUDGET` in the plugin environment) to a positive
duration such as `4m30s`, the default. It applies to unary and streaming
inference in both operator and stack catalogs. An unset or empty value uses
the default; the budget cannot be disabled. The Gateway imposes no separate
maximum on the configured duration, but an earlier incoming deadline still
takes precedence. See [Request duration](#request-duration) for how Grafana
versions differ.

The Gateway checks its settings and the catalog when Grafana starts it. If
something is wrong, it does not start, and Grafana's log says why.

The Gateway serves requests only when Grafana gives it the platform signing
keys, `GF_JWKS_URL` or `GF_JWKS`, to verify callers; older Grafana versions
name them `GRAFANA_JWKS_URL` and `GRAFANA_JWKS`, which it also reads. Without them,
it starts idle: it ignores its settings, serves nothing, and Grafana's log
warns that plugin requests will be rejected. A Grafana Cloud stack's own Grafana
runs the Gateway this way, because the platform serves the Gateway API
elsewhere.

## Choose who can use it

`access_mode` decides who can use the configured models:

- **`self-hosted`:** every user and service account that can use the app gets
  the configured models. Requests that bring their own provider keys are
  refused. Using the app takes the `plugins.app:access` permission on scope
  `plugins:id:grafana-aigateway-app`. Viewers have it for every app by
  default, through scope `plugins:*`, so to limit access, remove that
  permission from the basic roles and grant it on the Gateway's scope only to
  the roles that need it, as described in
  [Prevent Viewers from accessing an app plugin](https://grafana.com/docs/grafana/latest/administration/roles-and-permissions/access-control/plan-rbac-rollout-strategy/#prevent-viewers-from-accessing-an-app-plugin).
  Changing basic roles needs Grafana Enterprise. A plugin calling as itself,
  with no user, is refused unless it is listed in `access_internal_services`.
- **`cloud`:** for Grafana Cloud. Only the Grafana services listed in
  `access_internal_services` get the configured models. Every other user and
  service account brings its own provider key with each request.

Each `access_internal_services` entry is the service identity a caller
presents, the `serviceIdentity` claim of its access token, matched exactly. A
listed service gets the configured models in either mode, as itself and on
behalf of a user. In self-hosted Grafana, a plugin's service identity is
`plugin:<plugin ID>`, which needs a Grafana version that signs it
([grafana/grafana#139015](https://github.com/grafana/grafana/pull/139015)). List
only the plugins that may use the configured models without a user: a plugin
calling as itself has no Grafana role, so `plugins.app:access` doesn't limit it.

## Store model catalogs in Grafana

A stack can also store its own model catalogs in Grafana as `ModelCatalog`
resources, with each provider's API key held as a Grafana secure value, and
call their models through the catalog's own routes.

Admins manage catalogs on the app's **Model catalogs** page. Create a catalog
with a name and its first provider. Enter the provider type and API key, and
a [custom endpoint](#custom-endpoints) if needed. The app saves the catalog
without models, opens its page, and checks provider health once using the
saved key if you have permission. You can then connect more providers and add
models. You can remove the last model, but to remove the last provider you
must delete the catalog. Adding a model takes only the provider's model
ID, which applications then request it by; a model's details, such as another
ID, a display name, aliases and fallbacks, are edited from the model. Each
change is saved when you confirm it. A key you enter is sent once and never
shown again. An edit that doesn't replace a key keeps the stored one. When Grafana or the Gateway refuses
a change, the page shows the message it returns. Viewers and Editors see
catalogs read-only. The page follows each user's Grafana permissions, so
granting or removing `aigateway:catalogwriter` changes what it offers them.
You can also write catalogs through the API, for example:

```yaml
apiVersion: aigateway.ext.grafana.app/v1alpha1
kind: ModelCatalog
metadata:
  name: default
spec:
  providers:
    anthropic: { type: anthropic }
  models:
    balanced:
      name: Balanced
      primary: { provider: anthropic, model: claude-sonnet-4-6 }
secure:
  anthropic: { create: "<provider key>" }
```

Reads return `secure.anthropic.name: inline-<generated>` in place of the key.
Grafana creates that secret for the catalog and owns it there: replacing a key
deletes the old secret, and deleting the catalog deletes its secrets.

- `spec` uses the catalog format above without `apiKeyEnv`. Providers are
  named with lowercase letters, digits and `-`, and a custom `baseURL` must be
  [listed](#custom-endpoints).
- `spec.providers` must contain at least one provider. `spec.models` can be an
  empty map. Without an eligible provider listing, discovery then returns
  `{"models":[]}`. Calls return the unknown-model error unless a provider
  serves unlisted models. The [operator catalog](#serve-every-model-of-an-operator-provider)
  also allows an empty model map if a provider opts in
  when set.
- Each provider needs exactly one secure value with the provider's name. Reads
  return secret names, never keys. Updates can omit `secure` to keep the stored
  keys, and `remove` a key only together with its provider.
  See [Save a Claude on Vertex account](../docs/guides/gateway-authentication.md#save-a-claude-on-vertex-account)
  for the Vertex API fields and write-only credential, or
  [Save a Bedrock provider](docs/model-catalog.md#save-a-bedrock-provider-through-the-resource-api)
  for Bedrock's region and credential bundle.
- Catalogs aren't in folders. Viewers and Editors can read them (`aigateway:catalogreader`)
  and Admins can write them (`aigateway:catalogwriter`).
- The Gateway validates every create and update, so writes fail while the
  plugin is unavailable. Deletes always work.

### Serve every model of a provider

Providers connected in the app start with **Serve every model** on, including
the first provider in a new catalog. You can change the mode on the provider
card. This does not change existing providers: an omitted `serveAllModels`
field still means listed models only. In **Serve every model** mode, the picker
switches to **Blocked model IDs**; adding or removing an ID saves immediately.
While the switch is off, you can remove saved exclusions but cannot add new
ones. A blocked ID still cannot be added as a listed model.
Existing listed models stay visible and editable. To set exclusions and
enable serving in one API update, set `serveAllModels: true` and optionally `modelBlocklist: ["model-to-block"]`
on that provider in `spec.providers`.
The blocklist applies to language-model routing and matches exact,
case-sensitive backend IDs on that provider instance, not prefixes or other
accounts. On Vertex, entries use `anthropic/<model-id>` and also match IDs
that resolve to the same backend within that publisher.
The blocklist does not cover provider-hosted tool options that name their own
model. The blocklist stays saved when you turn unlisted serving off. A listed
model's primary or fallback cannot use a blocked target. Removing a listed
model does not block its backend ID; add the ID to the blocklist to stop
serving it through that instance.

Call an unlisted model as `<provider-instance>/<model-id>`, for example
`team-openai/gpt-5` for the instance named `team-openai`. Vertex requires
`<provider-instance>/anthropic/<model-id>`. Catalog Chat
Completions accepts the same selector in its `model` field. A listed ID or
alias wins if it matches the full selector. If no listed ID or alias matches,
a blocked selector returns `404 model_not_found`. Unlisted models have no
implicit fallback, but can use or be named in explicit `gateway.models`
fallbacks. The catalog's `/config` includes configured models and eligible
qualified IDs from opted-in providers' inventories that fit the discovery
ID format: up to 320 ASCII bytes, starting with a letter or digit, then letters,
digits, or `._:/@+-`. Listed IDs, aliases, and blocked IDs use the same format.
Listings are bounded
and best-effort, and provider failures do not hide configured models. An ID
can be callable even if discovery omits it, as long as both the full selector
and its backend ID fit the model ID format. Discovery reuses provider inventory
for up to 30 seconds per catalog revision. The next admitted discovery after
saving the catalog fetches fresh inventory. Discovery checks cached rows
before admitting missing inventories. Health and model-picker actions are
live and share admission separate from discovery: busy actions return `429`
without provider requests, and unsupported listings return `notChecked`.
Opening the saved Vertex picker reads the Anthropic publisher listing. It
does not check project access or call a model.

### Custom endpoints

Supported providers in stored catalogs and, in `cloud` mode, in the accounts
a caller brings can set a `baseURL` other than the provider's own endpoint.
Saved Vertex providers do not accept `baseURL`. The Gateway accepts only the
endpoints the operator lists:

```ini
[plugin.grafana-aigateway-app]
custom_endpoints = https://llm.corp.example/v1, https://eu.anthropic-proxy.example
```

Native OpenAI (`type: openai`) requires HTTPS, even if an HTTP URL matches
the list or points to loopback. Before upgrading, migrate native OpenAI endpoints
in the operator catalog, saved catalogs and BYOK requests to HTTPS with a
certificate trusted by the Gateway. Update the allowlist for saved catalogs and
BYOK. Other providers retain their existing endpoint rules.

- An endpoint matches an entry with the same scheme, host and port, and the
  same path or one below it: `https://llm.corp.example/v1/team` matches the
  first entry; `.../v10`, `http://...` and `...:8443/v1` don't. There are no
  wildcards, and `http` works only where listed.
- Paths with `.` or `..` segments, a backslash, a `;`, or an encoded `/`, `\`,
  `%` or `;` are refused.
- The provider's own endpoint needs no entry. Without the setting, only those
  endpoints work. Bedrock request accounts accept only a `baseURL` equivalent
  to their derived regional HTTPS Runtime endpoint, which counts as unset;
  listed alternatives are refused.
- The list is checked when a catalog is saved (`400`), on every call to a
  stored catalog (`424`) and on the accounts a call brings (`400`), without
  resolving or connecting to anything. Errors don't name the endpoint.

List only endpoints you control, or vendors whose DNS you trust: whoever
controls a listed host's DNS controls where requests and keys go. In `cloud`
mode, any user or service account can use a listed endpoint.

### Call a stored catalog

With a service account or caller-managed access token, use the catalog URL,
for example
`https://grafana.example.com/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/stacks-123/modelcatalogs/default`.

- ProviderWire clients use the catalog URL as the base URL and append
  `/config` or `/language-model`.
- With Go ProviderWire token exchange, keep the Gateway API root and select the
  catalog with `WithCatalog`. See the
  [authentication guide](../docs/guides/gateway-authentication.md#call-a-stored-stack-catalog).
- For an [OpenAI client](../docs/guides/openai-chat-completions.md), append
  `/v1` to the catalog base URL so the SDK calls
  `POST .../modelcatalogs/{name}/v1/chat/completions`.
- For a [Responses API client](../docs/guides/openai-responses.md), append `/v1`
  to the catalog base URL so the SDK calls
  `POST .../modelcatalogs/{name}/v1/responses`, and send `store: false`.
- For an [Anthropic client or Claude Code](../docs/guides/anthropic-messages.md),
  use the catalog URL as the base URL. The client calls
  `POST .../modelcatalogs/{name}/v1/messages`, and lists the catalog's models
  with `GET .../modelcatalogs/{name}/v1/models`.

- Editors and Admins can list and call catalog models (`aigateway:modelinvoker`).
  Viewers can read catalogs but not call them, and anonymous access can't
  call them even when Grafana's roles would allow it.
- A Grafana Cloud access policy token needs the
  `aigateway.ext.grafana.app/modelcatalogs:get` permission. `access_mode` and
  `access_internal_services` don't apply to catalog routes.
- Calls use only the catalog's models and keys, never the `model_catalog`
  setting or server keys, and refuse `providerOptions.gateway.byok`. Routing
  controls (`models`, `order`, `only`) and fallbacks work as for the
  configured models.
- An edit applies on the next call. A key rotated outside the catalog, without
  changing the resource, can take up to a minute to apply, because Grafana
  caches decrypted keys for that long.
- Removing a role, or revoking a token or access policy, can take longer to
  apply, because Grafana and Grafana Cloud cache permissions and tokens. The
  catalog page picks up changed permissions on a later reload, once Grafana's
  permission cache refreshes, and Grafana refuses writes the user can no longer
  make.
- Grafana itself answers `403` when the caller can't call the catalog and `404`
  when the catalog doesn't exist. These are Kubernetes `Status` documents, not
  Gateway error documents; both clients report them as errors with that status.
- A stored catalog that the Gateway can't use, such as one whose keys don't match
  its providers, gets a `424` `failed_dependency` error with a fixed message.
- This needs the Grafana version and feature toggles in
  [Requirements](#requirements). Grafana Cloud doesn't store secure values for
  plugin resources yet, so catalogs with keys are refused there.

### Allow Anthropic skills and server-side fallback in a stack catalog

Set [`skills`](#allow-anthropic-agent-skills) or
[`serverFallbacks`](#allow-anthropic-server-side-fallbacks) on an Anthropic
model's `primary` or a `fallback` entry through the ModelCatalog API. The
policy shapes match the operator catalog. Targets for the same provider
instance and backend model must agree on both policies. The catalog page
preserves them on save; to retarget an entry with a policy, use the API.

Without a policy, the candidate refuses that option. An unlisted
`<instance>/<model>` selector never inherits policies from a listed model.
For server-side fallback, explicit IDs must not match the instance's
blocklist, and `allowDefault: true` requires an empty blocklist, even when
the instance serves listed models only.

A custom skill uses the candidate's saved provider key and is available to
everyone who can call that candidate, subject to the key's Anthropic workspace
permissions. Caller-supplied container IDs remain refused.

## Settings

| Setting | Description |
|---|---|
| `model_catalog` | The model catalog YAML, usually read from a file with `$__file{}`. Optional: without it, the namespace routes list no configured models and refuse every model ID, while BYOK still works in `cloud` mode. |
| `access_mode` | `self-hosted` or `cloud`. Required. |
| `access_internal_services` | Comma-separated service identities of the Grafana services and plugins that get the configured models, in either mode; see [Choose who can use it](#choose-who-can-use-it). |
| `reasoning_seal_key` | Optional secret of at least 32 bytes that seals the reasoning value the Responses route returns in `encrypted_content`. Set the same value on every replica. Without it each process uses its own random key, so replayed reasoning is dropped after a restart or on another replica. See the [Responses guide](../docs/guides/openai-responses.md#supported-behavior). |
| `custom_endpoints` | Comma-separated base URLs that catalogs and BYOK accounts may use; see [Custom endpoints](#custom-endpoints). |
| `agento11y_*` | Optional export to Agent Observability; see [Monitor the Gateway](docs/text-observability.md#export-to-agent-observability). |
| `extensions` | Optional YAML configuration of a distribution's operator extensions; see [Extend Grafana AI Gateway](../docs/guides/gateway-extensions.md). |

## Limits

Grafana rejects some requests before they reach the Gateway, such as those with
an invalid token or a body that is too large. Those errors use Grafana's error
format, not the Gateway's. A body over 16 MiB gets `429 Too Many Requests` from
Grafana. Clients treat a 429 as retryable, but the same body fails every time,
so reduce it instead of retrying.

When Grafana has anonymous sign-in enabled, as the development setup does, a
request with a missing or invalid token reaches the Gateway as the anonymous
user and gets the Gateway's `403 forbidden` error instead of Grafana's `401`.

| Limit | Set by |
|---|---|
| Plugin route deadline: 60 seconds, except for the inference operations on Grafana 13.4+ | Grafana |
| Inference execution budget, unary and streaming: 4 minutes 30 seconds by default | Gateway (`inference_request_budget`) |
| Request size: 16 MiB | Grafana's plugin message size |
| Concurrency for ordinary routes, where configured | Grafana; marked inference on Grafana 13.4+ bypasses these ordinary in-flight limits |
| Process memory | The container memory limit |
| 8 provider attempts per request: a model's primary and fallbacks, or the provider keys a request brings for the selected provider | Gateway |
| 16 MiB per decoded non-streamed provider response; for Bedrock Converse and Mantle, also applies to every error response | Gateway |
| 16 MiB per native Bedrock ConverseStream event frame | Bedrock adapter |
| 512 Mi UTF-16 code units per native Responses SSE event, including Mantle | OpenAI Responses adapter |
| 64 Mi UTF-16 code units per native Anthropic Messages or OpenAI-compatible SSE event | Respective provider adapter |
| 10 seconds for a streaming provider call to receive response headers; unary calls use the inference request budget | Gateway |
| Provider redirects are not followed | Gateway |
| 30 seconds without activity in a stream | Gateway |
| 64 KiB model catalog; 1,024 model IDs and aliases in total, 128 aliases and 7 fallbacks per model; 320 ASCII bytes per public model ID and alias; 2,048 bytes per `name`, `description`, `providerName`, each `provider` and `model` value and each `serverFallbacks.models` entry | Gateway, at startup |
| The same model limits for `ModelCatalog` resources | Gateway, when a catalog is saved and each time a call uses it |

### Request duration

Grafana 13.4+ lets unary and streaming requests run past 60 seconds on eight
inference operations: `POST /language-model`, `POST /v1/chat/completions`,
`POST /v1/messages`, and `POST /v1/responses`, at namespace level and under
`/modelcatalogs/{name}`.
Older Grafana versions keep the 60-second route timeout for these operations.
Other routes keep their existing host limits.

The Gateway's `inference_request_budget` still bounds execution, and any
earlier incoming deadline takes precedence. The budget starts before model
selection and covers every fallback attempt and the stream without resetting.
When it expires, the Gateway reports a timeout in the response or as a terminal
event on an established stream, if the connection still allows a write.
Grafana's timeout can reach the plugin as cancellation instead. The plugin
counts cancellations separately from budget expiry, but filters out their
Debug log records. See [text observability](docs/text-observability.md).

Clients and proxies can impose shorter limits, and a Grafana or proxy restart
can still end an in-progress request. Allow a termination grace period longer
than the effective request bound plus cleanup time so in-progress requests
can finish. Host tracer shutdown shares the final-flush window.

### Memory

Each request holds its body and the provider response in memory, one event at a
time for a streamed response. Encoding a response as JSON can need several times
its size. Total memory grows with the number of requests running at once.
On Grafana 13.4+, marked inference bypasses Grafana's ordinary in-flight limits.
Set `GOMEMLIMIT` to about 85–90% of the container memory limit, so that the Go
runtime frees memory before the container runs out.

## Learn more

- [Gateway architecture](../docs/concepts/gateway-architecture.md) and
  [glossary](../docs/concepts/gateway-glossary.md): the request path and
  component boundaries.
- [Authenticate to the Gateway](../docs/guides/gateway-authentication.md):
  credentials for your applications.
- [Call the Gateway from Go](../docs/providers/grafana-gateway.md).
- [Monitor the Gateway](docs/text-observability.md): logs, metrics, traces and
  Agent Observability.
- [Sources](docs/sources.md): citations in model responses.
- [Model catalog package](docs/model-catalog.md): build your own model catalog
  in Go.

## Develop locally

From the repository root, build the plugin:

```bash
mise run build-ai-gateway-plugin
```

Then choose which Grafana to run with the development catalog:

- **OSS (default):** Run `mise run serve-ai-gateway` and open
  <http://localhost:3000>. This uses the same pinned nightly as the end-to-end
  tests. Set `GRAFANA_VERSION` to try another tag.
- **Enterprise:** Set `GRAFANA_LICENSE_TOKEN` to your Grafana Enterprise license
  in the environment, then run `mise run serve-ai-gateway-enterprise`. The task
  reads the root URL from the license; open that URL in your browser. Use a
  license for your local Grafana instance. Do not commit the license or put it
  in command arguments.

Both tasks use the same ports. Stop the running stack before switching.
Set `ANTHROPIC_API_KEY` if you want to call models.

Any Anthropic API key works. Create one with your own Anthropic account or
organization; this repository does not provide one. The automated tests use a
deterministic stand-in for Anthropic and need no key.

Then work from `ai-gateway/`:

| After changing | Run |
| --- | --- |
| The frontend | `pnpm dev`, and keep it running. The page reloads on each change. |
| The backend in `pkg/` | `mage -v build:linux` (`build:linuxARM64` on arm64), then `docker compose exec grafana pkill -f gpx_aigateway`. Grafana restarts the plugin. |
| `provisioning/grafana.ini` or `provisioning/aigateway/models.yaml` | `docker compose restart grafana` |

The Gateway refuses Grafana's anonymous sign-in. Create a service account token
to call it. For Enterprise, replace `http://localhost:3000` with the licensed
root URL without the final slash:

```bash
grafana=http://localhost:3000
routes=$grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default
name=gateway-dev-$(date +%s)
id=$(curl -fsS -H 'Content-Type: application/json' \
  -d "{\"name\":\"$name\",\"role\":\"Viewer\"}" $grafana/api/serviceaccounts | jq .id)
token=$(curl -fsS -H 'Content-Type: application/json' \
  -d "{\"name\":\"$name\"}" $grafana/api/serviceaccounts/$id/tokens | jq -r .key)
curl -H "Authorization: Bearer $token" $routes/config
```

`docker compose logs -f grafana` shows the logs, and
`docker compose down --volumes` stops Grafana and discards its data.

To test your changes:

```bash
mise run test-ai-gateway             # Go tests
mise run test-ai-gateway-frontend    # frontend checks
mise run test-ai-gateway-command     # client compatibility tests
mise run test-ai-gateway-e2e         # browser tests against Grafana
mise run validate-ai-gateway-plugin  # plugin package checks
```

See [Contributing](../CONTRIBUTING.md) for the rest of the development guide.

## License

Files in this directory are licensed under [AGPL-3.0-only](LICENSE). The SDK
is licensed under [Apache-2.0](../LICENSE).
