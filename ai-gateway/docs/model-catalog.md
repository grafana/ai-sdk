# Gateway model catalog

Use `ai-gateway/catalog` when an API lets clients discover or select models
through stable public names. A catalog can expose names such as `default`, `fast`, or
`balanced` while the service changes provider IDs, deployments, or fallback
order behind them.

The catalog resolves those names to models and returns listing metadata for a
model picker or API. The application still decides which authenticated users or
tenants may discover and invoke each model.

## Stack catalogs

This package builds a catalog inside your own Go service. The Gateway plugin
also serves stack catalogs: `ModelCatalog` resources that a Grafana stack
stores with its own provider keys and manages from the app. They use the
Gateway's catalog format, and you don't need this package to use them. See
[Store model catalogs in Grafana](../README.md#store-model-catalogs-in-grafana).

Creating a catalog in the app saves the first provider without listed models.
Suggestions use the saved credential on demand, never on save. Providers
other than Bedrock start with **Serve every model** on, so apps can call them
without listing a model first. Use `instance/model` for ordinary
providers and `instance/anthropic/model` for Vertex. In this mode, the picker
adds blocked IDs; Vertex stores them as `anthropic/model`. To add a listed model, turn off **Serve every model**,
choose or type an exact provider model ID, and select **Add model**. Manual
entry works even if suggestions are empty, incomplete, or unavailable.
Opening the Vertex picker reads the Anthropic publisher catalogue using the
saved credential. It suggests model IDs from the listing without filtering
by location. Known aliases use their canonical IDs. A suggestion doesn't
confirm that the model is offered in your region or that your project can
invoke it. The picker does not run a model. Connect
Google Vertex AI once, then select the Anthropic publisher on each primary or
fallback and enter a bare Claude model ID. The switch and blocklist edits save
immediately. Turning the switch off keeps the saved blocklist and lets you remove blocked
IDs without adding new ones. Existing listed models stay visible and editable.

Catalog discovery includes both configured models and qualified IDs from
eligible provider listings. It omits blocked IDs and selectors already used
by a listed ID or alias. A Vertex hint requires both an observed Anthropic
publisher listing row and a documented exact Claude ID for the saved location.
If no mapped, unblocked selector can be added, discovery does not probe that
Vertex instance. Hints do not attest to project access. Public IDs, aliases, and blocked IDs use up to 320
ASCII bytes, start with a letter or digit, and can include `._:/@+-` after it.
For example, `claude-sonnet-4@20250514` is valid. Results can be incomplete or
up to 30 seconds stale:
a qualified ID may still be callable when discovery omits it. A catalog save
invalidates discovery's inventory cache; health and live provider suggestions
do not reuse it.

After saving, select **Check health** on the catalog page to see which provider
model listings accepted the saved keys and which primary and fallback model
IDs appeared. The Model catalog writer role grants this action by default.
A listing can succeed even if inference is blocked by permissions, quota, or
billing. A model ID that is not listed may still work as a provider alias.
For Vertex, an explicit check exchanges the saved service-account credential
for a Google OAuth token and reads one publisher page. It reports whether
the identity can read that listing; it does not check any target's access.
No check calls a model or counts model tokens, and saving a Vertex provider
does not trigger a probe.

Listed Anthropic primaries and fallbacks can opt in to container skills and
Anthropic server-side fallback using the ModelCatalog API. The catalog page
keeps the policies on save but does not edit them or retarget entries that
carry them. Unlisted selectors do not inherit grants. See
[stack catalog policies](../README.md#allow-anthropic-skills-and-server-side-fallback-in-a-stack-catalog)
for account scoping and blocklist rules.

### Control whether clients can opt out of Gateway observability

On Grafana Cloud stacks with customer telemetry enabled, clients can record
model usage themselves instead of having the Gateway record it. Catalog writers
control this with **Allow clients to opt out of Gateway observability**. In the
catalog API, set `spec.allowClientObservabilityOptOut` to `false` to require
Gateway recording. Omit the field or set it to `true` to allow opt-out.

Send exactly one `X-Grafana-Coding-Agent-Capture: cli` header on authenticated
inference to a named catalog. If allowed, it skips both the Gateway's customer
model generations and model metrics for the call. Inference, catalog routing
counters, audits, and operator telemetry are unchanged. Send no header to keep
normal Gateway behavior; `gateway` also leaves Gateway recording unchanged.
The Gateway doesn't forward the header to model providers.

The header is a request to opt out, not proof that the client recorded usage.
If client recording fails, the Gateway doesn't record the call as a fallback.
If you turn the setting off, clients already configured to record usage keep
doing so until their configuration changes. Coordinate the switch to avoid
duplicate recording.

### Save a Bedrock provider through the resource API

To connect in the app, choose **Amazon Bedrock**, enter the AWS source region,
access key ID, secret access key, and the session token if your credential has
one. Grafana stores the whole credential in one secure slot. Use **Rotate
credential** to replace all parts; leaving the token blank removes it from the
replacement. Other edits keep the stored credential. Saving is not a connection
test and does not call AWS. Bedrock starts in listed-only mode.

Browse a saved instance or type an exact model or inference profile ID or ARN.
Prefer the ARN for an application profile. **Check health** makes bounded
read-only calls to the Bedrock control plane. `bedrock:ListFoundationModels`
and `bedrock:ListInferenceProfiles` grant those separate listing operations.
A partial result preserves the observed IDs; unobserved targets are not
checked. Even a complete listing does not verify inference access, Converse
compatibility, quotas, or billing. Manual IDs and aliases do not need listing
permissions.

The Bedrock picker has up to 30 seconds for both listing sources and any
continuation pages combined. Each upstream request still has 10 seconds to
return headers, and an earlier caller deadline or cancellation takes precedence.
A slow browse can occupy a shared listing slot for longer; the admission and
page limits, health checks, and discovery budgets are unchanged.

If you enable **Serve every model**, use `aws/amazon.nova-lite-v1:0` (where
`aws` is the saved instance) or `aws/<ARN>`. Listed IDs and aliases win lookup.
On that instance, blocking `amazon.nova-lite-v1:0` also blocks
`arn:aws:bedrock:us-east-2::foundation-model/amazon.nova-lite-v1:0`. The exact
case-sensitive final ID is shared by the short spelling and supported ARNs;
distinct ARNs with the same final ID also match. A profile's own ID is not its
destination model's ID. This blocklist is not a catalog-wide policy or a
substitute for IAM. An existing listed target must be removed or retargeted
before a conflicting block can be saved.

For example, create the following resource in your stack namespace (replace
the dummy credentials before sending the request over HTTPS):

```yaml
apiVersion: aigateway.ext.grafana.app/v1alpha1
kind: ModelCatalog
metadata:
  name: team
spec:
  providers:
    aws: {type: bedrock, region: us-east-2}
  models:
    balanced:
      name: Balanced
      aliases: [assistant]
      primary: {provider: aws, model: 'amazon.nova-lite-v1:0'}
secure:
  aws:
    create: '{"accessKeyId":"EXAMPLE","secretAccessKey":"EXAMPLE"}'
```

`create` is a single JSON-encoded string, not an object. For temporary AWS
credentials include their `sessionToken` in the same object. Keep all parts in
the secure value, never in `spec`. A resource read returns only the secure value
name. To keep the secret, omit the slot or send back that same name. To rotate,
update the same catalog with the current resource version and replace the
whole slot with a new `create` value before expiry; the Gateway does not
refresh sessions. A following invocation uses the new value when Grafana
supplies the updated resource. Never refer to another catalog's secret.

Use a restricted AWS principal. Grant `bedrock:InvokeModel` and, if you use
streaming, `bedrock:InvokeModelWithResponseStream` for the target and any
required project or inference-profile resources. The source region is
explicit; a cross-region inference profile can still process the request
elsewhere. Listing permissions are not needed to invoke a configured model.
There is no custom Bedrock endpoint or fallback to the deployment's AWS
identity. See [Converse permissions](https://docs.aws.amazon.com/bedrock/latest/userguide/conversation-inference.html)
and [cross-region profile permissions](https://docs.aws.amazon.com/bedrock/latest/userguide/geographic-cross-region-inference.html).

Before rolling back to a plugin with saved Bedrock but no unlisted Bedrock
support, disable unlisted serving and clear its blocklist. Before rolling
back to a plugin without saved Bedrock support, repoint or
remove affected targets, then remove the provider and its secure slot in the
same catalog update. This requires Grafana's plugin-kind secure storage;
[the Grafana Cloud limitation](../README.md#call-a-stored-catalog) is unchanged.

## Map public names to models

A catalog keeps three names separate:

```text
requested alias "default"
          ↓
canonical public ID "balanced"
          ↓
model-reported ID "claude-sonnet-5"
```

`ResolveModel` returns the canonical public ID and constructed model:

```go
resolved, err := models.ResolveModel(ctx, "default")
if err != nil {
	return err
}

fmt.Println(resolved.ID)              // balanced
fmt.Println(resolved.Model.ModelID()) // model-reported ID
```

The model-reported ID is separate from the canonical catalog ID. Middleware and
composite models can change what `ModelID()` reports. Use provider response
metadata to identify the provider and model that served a call.

## Combine catalog components

A gateway can combine several independent capabilities:

- The catalog owns public IDs, aliases, metadata, resolution, and listing.
- A registry constructs models from provider-oriented IDs such as
  `bedrock:model-id`.
- A fallback model tries ordered candidates after eligible failures.
- The application host owns authentication, authorization, and model visibility.

Applications that construct one model can pass it directly to the generation
APIs. Services that only resolve provider-oriented IDs can use a
[registry](../../docs/guides/fallback-and-registry.md).

## Create a static catalog

`NewStatic` stores models constructed during application startup:

```go
models, err := catalog.NewStatic([]catalog.StaticEntry{
	{
		Info: catalog.ModelInfo{
			ID:           "balanced",
			Name:         "Balanced",
			Description:  "General-purpose model",
			Aliases:      []string{"default"},
			Capabilities: []catalog.ModelCapability{"tools"},
		},
		Model: balancedModel,
	},
})
if err != nil {
	return err
}
```

Both `balanced` and `default` resolve to the same model and return `balanced` as
the canonical ID.

`ListModels` returns one row per canonical ID in sorted order:

```go
available, err := models.ListModels(ctx)
```

Use each row's aliases and capabilities to build a model picker. If you want
users to inspect provider choices, supply candidate metadata when creating the
catalog. You can modify a returned listing without changing the catalog.

## Construct models through a registry

`NewRegistry` maps each public route to an opaque ID accepted by an existing
`registry.Provider`:

```go
models, err := catalog.NewRegistry(
	providerRegistry,
	[]catalog.RegistryRoute{
		{
			Info: catalog.ModelInfo{
				ID:      "balanced",
				Aliases: []string{"default"},
			},
			ProviderModelID: "anthropic:claude-sonnet-5",
		},
	},
)
if err != nil {
	return err
}
```

Resolving `default` calls:

```go
providerRegistry.LanguageModel("anthropic:claude-sonnet-5")
```

The catalog returns `balanced` as the canonical public ID. Registry errors stay
in the returned error chain.

A public route can also hold a `fallback.Model`. Construct the fallback first,
then add it to a static catalog entry. See
[Fallback and registry](../../docs/guides/fallback-and-registry.md) for candidate selection, usage,
and provider attribution.

## Apply host policy and catalog guarantees

Authenticate requests before catalog access. Apply the same tenant,
entitlement, and feature rules to both operations:

- `ResolveModel` accepts IDs the caller can invoke.
- `ListModels` returns entries the caller can discover.

Both interfaces receive `context.Context`, allowing a host wrapper to read
request-scoped identity and policy. The built-in catalogs expose the configured
namespace; the host applies request-specific visibility.

Use `ModelInfo.Capabilities` to tell callers what they can do with a public model.
If that model has fallbacks, advertise only features that every candidate supports,
such as function tools or file inputs. Otherwise, a request that works on the
primary model may fail when a backup is needed.

Choose provider-specific settings that are valid for the models in the route.
Fallback does not adapt those settings for a different provider.

An unknown public ID returns an error matching `catalog.ErrUnknownModel` and
records the requested ID in `*catalog.UnknownModelError`. The error does not
list available models.

Catalog constructors validate:

- required canonical IDs;
- non-empty aliases and namespace collisions;
- non-nil static models;
- a non-nil registry provider and non-empty provider model IDs.

A registry-backed catalog resolves its configured provider model ID when
`ResolveModel` is called, so provider lookup errors occur at request time.

## Connect the catalog to a transport

Your service passes the request context and the requested model ID to
`ResolveModel`, calls the returned model, and uses `ResolvedModel.ID` in its
policy checks and logs. Map errors matching `catalog.ErrUnknownModel` to your
not-found response, and handle other errors as usual. The catalog does not
produce HTTP responses itself.

## Let clients see provider choices

A catalog can describe which providers and models stand behind each public
model. For example, `balanced` might use an Anthropic model first and an OpenAI
model as a fallback. Supply this candidate metadata when you create the
catalog; models without it can still be listed and selected.

Grafana AI Gateway returns these choices when clients list models. Clients
still select `balanced` or one of its aliases, not a candidate's model. The
list describes what the Gateway can try, not which provider answered a past
request, and it does not check that providers are available. Every client that
can list models sees these choices, so check that they may. See
[discovering models from Go and TypeScript](../../docs/providers/grafana-gateway.md#discover-and-select-public-models)
for client examples.

## Reference

- [`ai-gateway/catalog` package](https://pkg.go.dev/github.com/grafana/ai-sdk/ai-gateway/catalog)
- [`registry` package](https://pkg.go.dev/github.com/grafana/ai-sdk/registry)

---

← [AI Gateway](../README.md) · [SDK documentation](../../docs/README.md)
