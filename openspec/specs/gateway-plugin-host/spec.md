# gateway-plugin-host Specification

## Purpose
Run the Gateway as a Grafana App Platform app plugin backend serving ProviderWire, Chat Completions and Anthropic Messages as namespaced routes, with configuration, access, health and transport lifecycle owned by the host.

## Requirements

### Requirement: Gateway app manifest
The Gateway SHALL be one Grafana app plugin. Its manifest SHALL serve one API version with exactly thirteen namespaced custom routes and only the `ModelCatalog` and `Middleware` kinds. It SHALL declare validation admission, no mutation or conversion hooks, and no other routes, kinds or hooks.

#### Scenario: Committed manifest declares only the supported routes
- **WHEN** the committed generated manifest is inspected
- **THEN** it SHALL declare one version with only the five namespace routes and the eight `ModelCatalog` subresource routes, and the `ModelCatalog` and `Middleware` kinds as its only kinds
- **AND** each catalog route SHALL declare a `get` access check on its `modelcatalogs` subresource (`config`, `language-model`, `messages`, `health`, `available-models`, `chat-completions` or `responses`; `v1/models` uses `config`), and the namespace routes SHALL declare none

#### Scenario: Plugin identity is fixed
- **WHEN** the backend is built by any supported method, including plain `go build` in tests
- **THEN** it SHALL identify as the plugin ID declared in the plugin metadata

#### Scenario: Undeclared path or method
- **WHEN** a request targets another path under the plugin's group version that is not a declared kind, or a declared route with another method
- **THEN** the Gateway SHALL perform no discovery, selection or provider work for it

### Requirement: ProviderWire semantics on platform routes
The `config` and `language-model` routes SHALL accept and return the registered ProviderWire V4 discovery and language-model protocol: request headers, JSON bodies, SSE framing, terminal frames and Gateway error documents. Clients SHALL address them by using `/apis/<group>/<version>/namespaces/<namespace>` as the ProviderWire API prefix.

#### Scenario: Registered Vercel client uses the route prefix
- **WHEN** the registered `createGateway` client is configured with the route prefix as `baseURL` and performs unary and streaming calls
- **THEN** it SHALL reach the `language-model` route with unchanged method, protocol headers and semantic body, and SHALL consume the responses as it consumes ProviderWire responses

#### Scenario: Gateway-produced errors keep their document
- **WHEN** the Gateway rejects an accepted route request for validation, policy or provider reasons
- **THEN** the response SHALL use the existing fixed ProviderWire error document and status for that reason

#### Scenario: Credential headers reach the plugin
- **WHEN** a route request reaches the Gateway with `Authorization`, `X-Access-Token`, `X-Grafana-Id` or `Cookie` headers that the host did not strip
- **THEN** those values SHALL NOT enter logs, metrics, exports, ProviderWire bodies or native provider requests

#### Scenario: Platform-produced errors are outside the Gateway document
- **WHEN** the platform rejects a request before the plugin handles it, such as failed authentication or an exceeded platform deadline
- **THEN** the Gateway SHALL NOT be required to produce that response, and documentation SHALL state that such responses are not ProviderWire error documents

### Requirement: Incremental streaming through the host
The `language-model` route SHALL deliver every complete SSE frame to the plugin host as soon as it is written, without buffering the remaining stream. Caller cancellation propagated by the host SHALL cancel the model call. Dispatch SHALL take the namespace from the route information the host verified, not from a separately parsed path segment.

#### Scenario: Stream frames arrive incrementally
- **WHEN** a provider emits stream parts with delays between them
- **THEN** the client SHALL receive each corresponding frame before the provider emits the next part

#### Scenario: Caller abandons a stream
- **WHEN** the caller disconnects or cancels during streaming
- **THEN** the model context SHALL be canceled and the stream SHALL be drained within the existing drain bounds

### Requirement: No standalone server surface
The Gateway SHALL NOT create network listeners or HTTP servers of its own beyond the plugin protocol transport, install signal-driven cancellation, serve liveness, readiness or metrics HTTP routes, or be distributed as a standalone command or container image. Request admission, transport security and network exposure SHALL belong to the plugin host.

#### Scenario: Plugin starts
- **WHEN** the plugin process starts under its host
- **THEN** it SHALL expose its functionality only through the plugin host protocol, with no Gateway-owned listener or signal handler

#### Scenario: Legacy paths are requested
- **WHEN** a caller requests `/api/v1/aisdk/config`, `/api/v1/aisdk/language-model`, `/live`, `/ready` or `/metrics`
- **THEN** no Gateway handler SHALL serve the request

### Requirement: Host-compatible configuration
The Gateway SHALL read settings, including the optional bounded strict model catalog document, as `GF_PLUGIN_<KEY>` variables that Grafana derives from its plugin configuration section, without arguments or file access. Documentation SHALL state how each host supplies them. Authentication, listener and Cloud-ingress settings SHALL NOT be accepted. Invalid configuration SHALL fail startup of a non-idle Gateway before any request, without exposing secrets.

#### Scenario: Legacy authentication blocks are present
- **WHEN** the model catalog contains an `auth` or `server` block
- **THEN** startup SHALL fail with a secret-safe unknown-field error

#### Scenario: Settings from the Grafana configuration section
- **WHEN** Grafana's configuration has a `[plugin.grafana-aigateway-app]` section with `access_mode` and `model_catalog`
- **THEN** the Gateway SHALL start with those settings, read from `GF_PLUGIN_ACCESS_MODE` and `GF_PLUGIN_MODEL_CATALOG`

#### Scenario: Catalog file through Grafana expansion
- **WHEN** a self-hosted operator sets `model_catalog = $__file{<path>}`
- **THEN** Grafana SHALL supply the file's contents as `GF_PLUGIN_MODEL_CATALOG`, and the Gateway SHALL NOT open the file itself

#### Scenario: Missing or oversized model catalog
- **WHEN** `GF_PLUGIN_MODEL_CATALOG` is unset, blank or larger than 64 KiB
- **THEN** an unset or blank catalog SHALL start the Gateway without an operator catalog and without resolving any operator provider key
- **AND** an oversized catalog SHALL fail startup with a reason that names the setting without its value

#### Scenario: Startup failure is logged with its reason
- **WHEN** configuration or construction fails at startup
- **THEN** the Gateway SHALL log the failure with its reason before exiting
- **AND** the reason SHALL name the failing setting or provider without the setting's whole value or credentials; it MAY name catalog keys and identifiers such as model IDs, provider names and `apiKeyEnv` variable names

#### Scenario: Environment-only startup
- **WHEN** the host starts the plugin with no arguments and a valid environment, with or without the model catalog
- **THEN** the Gateway SHALL construct its catalog, BYOK factories and telemetry, and serve requests

#### Scenario: Host without platform signing keys
- **WHEN** a host such as a Grafana Cloud stack's own Grafana starts the plugin without a platform signing-key source or any Gateway settings
- **THEN** the plugin SHALL keep running idle instead of exiting

### Requirement: Plugin health reporting
The plugin health check SHALL be served only after configuration, the catalog, telemetry and request handlers are constructed, or after the Gateway started idle without a platform signing-key source; construction failure SHALL end startup instead. Health results SHALL use fixed messages without configuration values, endpoints or credentials.

#### Scenario: Health after successful startup
- **WHEN** the host checks plugin health after startup completes without an access token or with a verified token covering the requested namespace
- **THEN** the result SHALL be healthy with a fixed message

#### Scenario: Health of an idle Gateway
- **WHEN** the host checks the health of a Gateway that started idle without sending an access token
- **THEN** the result SHALL be healthy with a fixed message

#### Scenario: Unverifiable or out-of-scope health token
- **WHEN** a plugin protocol v2 health request carries an access token that cannot be verified or does not cover the requested namespace
- **THEN** the Gateway SHALL refuse the request without reporting healthy or disclosing the token
- **AND** an idle Gateway SHALL refuse the token-bearing request because no verifier is configured, even if the token was issued by the host

### Requirement: Idle legacy protocol token refusal
An idle Gateway SHALL refuse token-bearing plugin protocol v2 requests before invoking their handlers. It SHALL NOT use a presented token as an unverified identity or continue under the plugin's identity.

#### Scenario: Legacy call with no verifier
- **WHEN** an idle Gateway receives a plugin protocol v2 request with an access token
- **THEN** the request SHALL fail authentication without logging or returning the token

### Requirement: Host-owned lifecycle and bounded final flush
Draining in-flight requests SHALL belong to the host; the Gateway SHALL NOT depend on receiving a termination signal and SHALL NOT cancel requests on its own when shutdown begins. After the plugin protocol server stops, the Gateway SHALL flush Agent Observability records, attempt records and extension observations, and close extension instances, concurrently under one shared deadline of 1 second, then exit. Records emitted after the flush starts SHALL be dropped and counted, not block or fail.

#### Scenario: Host stops the plugin
- **WHEN** the host stops the plugin process through the plugin protocol, with host tracing unconfigured or its shutdown completing promptly
- **THEN** the Gateway SHALL run its final flush without a termination signal and exit before the host's forced-kill delay

#### Scenario: Final flush exceeds budget
- **WHEN** queued telemetry cannot be delivered within the final-flush budget
- **THEN** the Gateway SHALL abandon it, account for the loss with bounded counters or fixed diagnostics, and exit before the budget ends

#### Scenario: Deployment guidance matches request bounds
- **WHEN** operator documentation describes deployment
- **THEN** it SHALL state that the host's termination grace period must exceed the effective inference request bound plus drain time, and that host tracer shutdown shares the final-flush window

#### Scenario: Extension close shares the budget
- **WHEN** an extension instance's close blocks, fails or panics during the final flush
- **THEN** the Gateway SHALL stop waiting for a blocked close at the shared deadline, count a close that fails or panics, and still flush the other sinks and exit before the budget ends

### Requirement: Protocol test host
Deterministic tests SHALL serve the Gateway through the real plugin protocol, from HTTP through the plugin route and admission RPCs to the Gateway handlers, with test-signed delegated tokens and fake native providers. Cross-language suites SHALL launch the built plugin executable as a plugin host does. The test host SHALL be test-only, SHALL NOT be shipped or documented as a supported server or as evidence of the platform's deadline value or draining, and MAY apply a route deadline.

#### Scenario: Test host exercises the protocol hop
- **WHEN** a client test sends a request to the test host
- **THEN** the request SHALL reach the Gateway through the same route protocol and identity delegation the plugin host uses, rather than calling Gateway handlers directly

#### Scenario: Real plugin process under test
- **WHEN** a cross-language suite starts the test host
- **THEN** the Gateway SHALL run as the built plugin executable, and health, metrics collection, relayed logs and stop SHALL be observed through the plugin protocol

#### Scenario: Legacy command evidence
- **WHEN** an existing requirement cites authenticated command evidence
- **THEN** that evidence SHALL be produced through this test host

#### Scenario: Test host is not shipped
- **WHEN** the plugin package is built
- **THEN** it SHALL contain no test host executable or configuration

#### Scenario: Manifest kinds in the test host
- **WHEN** a test creates, gets, updates or deletes an object of a kind the manifest declares
- **THEN** the test host SHALL store it in memory, send the plugin an admission review for each operation the kind declares, and refuse the write when the plugin denies it
- **AND** the test host SHALL NOT be cited as evidence of the platform's schema validation, pruning or authorization of kinds

#### Scenario: Secure values in the test host
- **WHEN** a test host write carries secure values
- **THEN** the test host SHALL apply the platform's inline semantics (create, remove, keep omitted keys, keep unchanged names) after admission, and return only names on reads

#### Scenario: Subresource routes in the test host
- **WHEN** a test calls a path below a stored object of a declared kind
- **THEN** the test host SHALL forward it with the object as the route's parent: its resource, name, resource version, JSON and the decrypted values it holds for the object's secure keys
- **AND** a missing object SHALL get `404` without a route call, and the test host SHALL NOT be cited as evidence of Grafana's declared access checks or decryption

### Requirement: Test host credential shapes
The test host SHALL accept service account tokens only as an `Authorization` bearer and access tokens only as `X-Access-Token`. It SHALL delegate them with actor chains shaped like the platform's, SHALL verify delegated token audience and namespace through the same plugin authenticator and plugin ID as production, and SHALL run in either access mode.

#### Scenario: Platform actor chains
- **WHEN** the test host delegates a direct service call, an on-behalf-of user call, a relayed call or a front-door user or service-account call
- **THEN** the delegated token SHALL carry the same actor order and service identities the platform produces for that flow

#### Scenario: Access token in the wrong header
- **WHEN** a client sends an access token as an `Authorization` bearer
- **THEN** the test host SHALL NOT map it to an internal service identity

### Requirement: Exact-client evidence through the test host
Go and the exact registered Vercel clients SHALL prove service-account behavior through the protocol test host in both access modes. Go SHALL prove configured discovery, unary and streaming behavior for internal callers, including on-behalf-of user calls. Vercel internal-caller access SHALL NOT be claimed until verified against the platform. Synthetic provider responses SHALL NOT be described as live-provider or deployed-platform evidence.

#### Scenario: Internal caller uses configured models
- **WHEN** the Go client authenticates as an allowlisted internal service in `cloud` mode, directly or on behalf of a user
- **THEN** configured discovery, unary and streaming calls SHALL succeed using configured accounts and canonical identity

#### Scenario: User or service account uses BYOK
- **WHEN** both clients authenticate as a service account in `cloud` mode and send request-scoped provider credentials
- **THEN** unary and streaming BYOK calls SHALL succeed, and discovery SHALL return the fixed BYOK unsupported-operation error

#### Scenario: Service account uses the catalog in self-hosted mode
- **WHEN** both clients authenticate as a service account in `self-hosted` mode
- **THEN** configured discovery, unary and streaming calls SHALL succeed using configured accounts

#### Scenario: High-level calls keep SDK-prepared requests
- **WHEN** Go `StreamText` or registered TypeScript `generateText` and `streamText` send supported text-only calls with explicit or omitted output-token limits
- **THEN** the tests SHALL preserve SDK-prepared automatic choice and body headers, including User-Agent, and native defaults SHALL apply only to omitted limits

#### Scenario: Credentials stay out of payloads and sinks
- **WHEN** requests carry sentinel platform credentials and BYOK keys
- **THEN** platform credentials SHALL be absent from ProviderWire bodies, native provider requests and automatic server logs, metrics and exports, while BYOK keys reach only the selected native provider

### Requirement: Host deadline reaches the plugin
A deadline the host sets on a route RPC SHALL reach the Gateway as the deadline of the route request's context, and its expiry SHALL cancel selection and the model call. The Gateway SHALL classify the outcome from the request context's error, which the route RPC reports as a cancellation. The Gateway SHALL keep the incoming route context intact and derive a separate inference execution context bounded by the earlier of the incoming deadline and its own execution budget.

#### Scenario: Route deadline carried into the plugin
- **WHEN** the test host forwards a language-model request with a route deadline
- **THEN** the Gateway's request context SHALL carry a deadline no later than the route deadline

#### Scenario: Route deadline ends a blocked call
- **WHEN** a fake native provider blocks past the route deadline, in unary and streaming mode
- **THEN** the native request SHALL be canceled once the deadline expires, and the plugin SHALL start no further attempt
- **AND** the Gateway SHALL record the outcome as the request context's error reports it, without inferring a timeout from the deadline

#### Scenario: Route without a deadline
- **WHEN** the test host forwards a request without a route deadline
- **THEN** the incoming request context SHALL carry no deadline, the inference execution context SHALL carry the Gateway budget's deadline, and caller cancellation SHALL still cancel the native request

### Requirement: Adapter route table
The Gateway SHALL compose its routes from one table. Each entry SHALL declare a method, a path under the namespaced route prefix, a fixed telemetry label, an adapter handler and that adapter's host-error writer. Every entry SHALL get the shared access decision and request telemetry. Adding an entry SHALL NOT require changes to dispatch, access, settings, catalog, discovery-listing or telemetry code.

#### Scenario: Entry receives host composition
- **WHEN** a request matches an entry's method and path
- **THEN** the access decision SHALL run before the entry's handler, and the request observation SHALL carry that entry's label

#### Scenario: Refused caller on any entry
- **WHEN** access policy refuses a caller on any entry
- **THEN** that entry's host-error writer SHALL write the permission document, and the Gateway SHALL NOT read the request body or call the handler, the catalog or a provider

#### Scenario: No Gateway body bound on entries
- **WHEN** an accepted request on any entry carries a body larger than the former Gateway body bound
- **THEN** the entry's handler SHALL receive the whole body, and only the platform's route message size SHALL bound it

#### Scenario: Invalid table
- **WHEN** the table has an entry with an empty method, a `HEAD` method, a path that does not start with `/` or ends with `/`, an empty or `unmatched` label, a missing handler or writer, the same method and path as another entry, or a pattern that conflicts with another entry
- **THEN** Gateway construction SHALL fail before any request is served

### Requirement: Route table matches the manifest
The production route table SHALL declare exactly the method and path pairs of the committed manifest's custom routes. A request that matches no entry, including another method on a declared path, SHALL perform no access decision, discovery, selection or provider work, and SHALL be labeled unmatched.

#### Scenario: Production table and manifest agree
- **WHEN** the production route table is compared with the committed manifest
- **THEN** both SHALL contain only `GET config`, `POST language-model`, `POST v1/chat/completions`, `POST v1/messages` and `POST v1/responses` under `namespaces/{namespace}/`, and `GET config`, `GET v1/models`, `POST language-model`, `POST v1/messages`, `POST v1/chat/completions`, `POST v1/responses`, `POST health` and `POST available-models` under `namespaces/{namespace}/modelcatalogs/{name}/`

#### Scenario: Undeclared path or method
- **WHEN** a request targets another path under the route prefix, or a declared path with another method, including `HEAD` on either `config` route or on `v1/models`, or `GET` or `HEAD` on `health` or `available-models`
- **THEN** no catalog, selection or provider call SHALL occur, and the response SHALL NOT be a Gateway error document

### Requirement: Closed host-error categories
Host code SHALL report its own failures through a closed set of host-error categories: permission, internal, BYOK discovery unsupported and catalog configuration. Each adapter SHALL write a fixed document for each category. The host SHALL NOT define an authentication category, because the platform authenticates callers before the plugin runs.

#### Scenario: ProviderWire host documents are unchanged
- **WHEN** ProviderWire writes the permission, internal or BYOK discovery unsupported host error
- **THEN** the status, headers and body SHALL be byte-identical to the documents written before this change

#### Scenario: Catalog configuration host error
- **WHEN** catalog route discovery finds a parent catalog that fails its checks or lacks a provider key
- **THEN** ProviderWire SHALL write the same fixed document as the runtime's catalog configuration category

#### Scenario: Adapter-owned format
- **WHEN** a host failure occurs on an entry whose adapter is not ProviderWire
- **THEN** the response SHALL use that adapter's document for the category, not ProviderWire's

### Requirement: Host-owned discovery listing
The host SHALL own the discovery decision and listing. Configured access SHALL list the operator catalog, catalog access its route's parent catalog, BYOK access SHALL get the BYOK-discovery-unsupported host error without listing, and other callers the permission error. A listing that panics or fails, or a projection that fails, SHALL produce the internal host error. The adapter SHALL own only the projection of listed models into its document.

#### Scenario: Configured discovery document is unchanged
- **WHEN** a configured caller requests `config`
- **THEN** the ProviderWire discovery document SHALL be byte-identical to the one written before this change, and the configured-discovery Go and TypeScript suites SHALL pass unchanged

#### Scenario: BYOK discovery
- **WHEN** a BYOK caller requests `config` in `cloud` mode
- **THEN** the response SHALL be the fixed BYOK discovery unsupported document, with zero catalog listings

#### Scenario: Catalog route discovery
- **WHEN** a caller with catalog access requests a catalog route's `config`
- **THEN** the response SHALL list the parent catalog's models, and a parent that fails its checks SHALL get the catalog configuration host error

#### Scenario: Listing panics
- **WHEN** the catalog lister panics or returns an error
- **THEN** the response SHALL be the internal host error, with no partial document

### Requirement: Second-adapter composition evidence
Tests SHALL register a test-only adapter, which is not ProviderWire, on an extra route-table entry next to the production entries. This SHALL require no changes to dispatch, access, settings, catalog, discovery-listing or telemetry code. The test adapter SHALL NOT be part of the built plugin.

#### Scenario: Test adapter on an extra route
- **WHEN** configured, BYOK and refused callers send requests to the test adapter's route
- **THEN** refusal SHALL use the test adapter's format without reading the body, observations SHALL carry its label, and accepted calls SHALL run through the shared selector, runtime and option translation

#### Scenario: Test adapter is not shipped
- **WHEN** the plugin backend's package dependencies are listed
- **THEN** they SHALL NOT include the test adapter

### Requirement: Adapter contract documentation
Godoc SHALL describe the adapter contract: what an adapter supplies (a route handler over the shared runtime, a host-error writer, an optional discovery projection and an optional per-request option translator) and what the host provides (access, telemetry, selection, listing and per-attempt translation).

#### Scenario: Developer adds an adapter
- **WHEN** a developer reads the adapter contract godoc and the architecture walkthrough
- **THEN** they SHALL find each item an adapter supplies, each item the host provides, and the one route-table entry needed to register an adapter

### Requirement: Public composition entrypoint
A public Go package in the Gateway module SHALL expose one entrypoint that runs the plugin backend from an options value. The entrypoint SHALL own the plugin runtime, the plugin ID, the platform authenticator, the process logger, environment and metrics registerer, the app provider callback that receives the host's API access configuration, the lifecycle events and the final flush. Options SHALL NOT override any of them.

#### Scenario: Shipped main is a thin caller
- **WHEN** the shipped plugin backend starts
- **THEN** its `main` SHALL only call the entrypoint with the shipped extension definitions and no mandatory extension, and exit non-zero when the entrypoint reports failure
- **AND** startup, idle, health, lifecycle events, final flush and exit behavior SHALL be unchanged

#### Scenario: Distribution compiled from another module
- **WHEN** a Go module outside the Gateway module imports the package and calls the entrypoint with zero options, or with an extension it defines
- **THEN** it SHALL compile without importing any Gateway internal package

#### Scenario: Distribution keeps the plugin identity
- **WHEN** any distribution runs the entrypoint
- **THEN** the plugin SHALL identify as the plugin ID declared in the plugin metadata and verify delegated tokens with the same authenticator as the shipped backend

#### Scenario: No implicit registration
- **WHEN** a distribution imports the package
- **THEN** importing SHALL register nothing; behavior SHALL depend only on the options passed to the entrypoint and the host environment

#### Scenario: Ambient App runner selection
- **WHEN** the environment includes an App SDK runner-selection value outside the Gateway's configuration contract
- **THEN** it SHALL NOT change the Gateway's runner selection or prevent an otherwise valid startup

### Requirement: Experimental composition API
The public composition package SHALL be documented as v0 and experimental: its API MAY change in any minor release. Documentation SHALL NOT present it as a stable extension contract.

#### Scenario: Package documentation states stability
- **WHEN** a developer reads the package documentation
- **THEN** it SHALL state that the API is v0, experimental and may break in minor releases

### Requirement: Kinds served by the plugin app
The plugin app SHALL manage each manifest kind with exactly the admission handlers the manifest declares, next to the route handler, and SHALL start no informers, watchers or reconcilers for them. The `Middleware` validator SHALL decide with the public tenant types, the distribution's extension definitions and whether the plugin has API access. An idle Gateway SHALL refuse every admission review, so writes fail closed on a host that delegates no requests to it.

#### Scenario: App and manifest agree
- **WHEN** the app is built from the committed manifest
- **THEN** every declared kind SHALL be managed and each declared admission capability SHALL have its handler, with no undeclared handler

#### Scenario: Admission through the plugin protocol
- **WHEN** the host sends an admission review for a `ModelCatalog` with a delegated token
- **THEN** the plugin SHALL authenticate it like a route call and answer with the catalog validator's decision

#### Scenario: Middleware admission through the plugin protocol
- **WHEN** the host sends an admission review for a `Middleware` with a delegated token
- **THEN** the plugin SHALL authenticate it like a route call and answer with the decision for the public tenant types, the extension definitions the distribution passed and the plugin's API access

#### Scenario: Idle Gateway
- **WHEN** an idle Gateway receives an admission review
- **THEN** it SHALL refuse it without validating the object

### Requirement: Namespace routes unchanged by kinds
Declaring a kind SHALL NOT change the namespace `config` and `language-model` routes: their methods, access decisions, statuses, headers, bodies, streaming and Gateway error documents SHALL stay as they were with a routes-only manifest.

#### Scenario: Routes against Grafana with the kind declared
- **WHEN** the end-to-end suite calls the namespace routes on Grafana with the manifest that declares the Gateway's kinds
- **THEN** discovery, language-model error documents and undeclared-method responses SHALL match what the same tests observe with the routes-only manifest

### Requirement: Extension options on the entrypoint
The entrypoint options SHALL select only the distribution's extension definitions and which of them are mandatory. Definitions and the mandatory list SHALL be validated before the Gateway reads any setting, including when it would start idle, so an invalid build fails startup on every host.

#### Scenario: Invalid definitions on an idle host
- **WHEN** a distribution passes two definitions with the same name and the host supplies no platform signing keys
- **THEN** startup SHALL fail naming the duplicate instead of starting idle

#### Scenario: Idle host with valid definitions
- **WHEN** a distribution passes valid definitions and the host supplies no platform signing keys
- **THEN** the Gateway SHALL start idle without reading the extension setting or constructing any extension

### Requirement: Operator extension setting
The Gateway SHALL read operator extension configuration from the `extensions` setting (`GF_PLUGIN_EXTENSIONS`): one strict YAML mapping from extension name to an entry with optional `enabled`, optional `config` and an optional `secrets` mapping from each declared secret's name to the environment variable holding it. An unset or blank setting SHALL mean no entries. The setting SHALL be at most 64 KiB, and aliases, merge keys, unknown or repeated keys and trailing documents SHALL be refused.

#### Scenario: Entry with a secret
- **WHEN** the setting is `quota: {config: {limit: 100}, secrets: {apiKey: GF_PLUGIN_QUOTA_KEY}}` and `quota` declares secret `apiKey`
- **THEN** the `quota` factory SHALL receive the configuration `{"limit": 100}` and the secret `apiKey` read from `GF_PLUGIN_QUOTA_KEY`

#### Scenario: Unknown extension or secret
- **WHEN** the setting names an extension the distribution does not register, or an entry names a secret its extension does not declare
- **THEN** startup SHALL fail naming the setting, the extension and the secret, without their values

#### Scenario: Unsupported entry key
- **WHEN** an entry has a key other than `enabled`, `config` and `secrets`
- **THEN** startup SHALL fail naming the setting, without the entry's values

#### Scenario: Oversized or malformed setting
- **WHEN** the setting is larger than 64 KiB, is not a mapping, or uses an alias
- **THEN** startup SHALL fail with a reason that names the setting without its value

### Requirement: Extension secret handling
Extension secrets SHALL be read from the environment only after every setting, the model catalog and the extension configuration are validated. An unset or empty secret variable of an enabled extension SHALL fail startup naming the variable, not its value. Resolved secret values SHALL be redacted from Gateway-produced failure summaries like configured provider keys.

#### Scenario: Missing secret
- **WHEN** an enabled extension's entry maps secret `apiKey` to `GF_PLUGIN_QUOTA_KEY` and the variable is unset
- **THEN** startup SHALL fail naming `GF_PLUGIN_QUOTA_KEY`

#### Scenario: Provider echoes an extension secret
- **WHEN** a provider failure message contains a resolved extension secret
- **THEN** the published failure summary SHALL redact it

#### Scenario: Disabled extension
- **WHEN** an entry sets `enabled: false` and names an unset secret variable
- **THEN** startup SHALL succeed without reading that variable

### Requirement: Catalog route parent check
Before using a catalog route's decrypted values, the Gateway SHALL check that the route carries a parent object whose group, version, kind, namespace and name match the route's group, version, `ModelCatalog`, namespace and `{name}`. A missing or mismatched parent SHALL fail with the internal host error before the body is read, with no access decision, listing, selection or provider work.

#### Scenario: Parent names another catalog
- **WHEN** a catalog route for `team` receives a parent named `other`, or one from another namespace
- **THEN** the response SHALL be the internal host error, and no decrypted value SHALL reach selection or a provider

#### Scenario: Route without a parent
- **WHEN** a catalog route request carries no parent object
- **THEN** the response SHALL be the internal host error

#### Scenario: Parent whose spec does not decode
- **WHEN** an authorized, otherwise valid request carries a matching parent whose spec does not decode or whose required maps are absent or null
- **THEN** each catalog route SHALL return its fixed catalog configuration error (`424`) with no provider requests
- **AND** the Gateway SHALL NOT use partially decoded configuration or decrypted values

#### Scenario: Parent whose identity does not decode
- **WHEN** the parent is not JSON, or its API version, kind, namespace or name cannot be read
- **THEN** the response SHALL be the internal host error

### Requirement: Tenant configuration API access from the host
The app provider callback SHALL hand the API access configuration the host supplies to the Gateway's tenant configuration reader before any request is served. The reader SHALL use only that configuration and SHALL start no informer or watch. When the host supplies none, the Gateway SHALL treat the plugin as having no API access.

#### Scenario: Host supplies API access
- **WHEN** the plugin runtime builds the app with API access for the Gateway's group
- **THEN** the Gateway SHALL read `Middleware` resources through that configuration, as the plugin

#### Scenario: Host supplies no API access
- **WHEN** the plugin runtime builds the app without API access configuration
- **THEN** the Gateway SHALL make no reads and apply "Tenant configuration without API access"

#### Scenario: Idle Gateway
- **WHEN** a Gateway that started idle builds its app
- **THEN** it SHALL construct no reader

### Requirement: Opt-in local Enterprise host
The local Gateway development environment SHALL offer an explicit Grafana Enterprise option. Default local development and browser tests SHALL continue to use Grafana OSS.

#### Scenario: Developer opts in to Enterprise
- **WHEN** the developer runs the Enterprise task with a local Enterprise license supplied through the environment
- **THEN** the task SHALL pass the license and the exact root URL from its subject to Grafana without printing either value
- **AND** Grafana SHALL load the Gateway plugin with managed service accounts enabled

#### Scenario: Developer runs the Enterprise task without a license
- **WHEN** the developer runs the Enterprise task without a license in the environment
- **THEN** the task SHALL report the missing license and exit without starting Grafana

### Requirement: Long-running inference operations
The Gateway app manifest SHALL declare the Boolean extension `x-grafana-long-running: true` on exactly the POST operations for `/language-model`, `/v1/chat/completions`, `/v1/messages`, and `/v1/responses` at both namespace scope and under `/modelcatalogs/{name}`. Other operations SHALL omit the extension. Paths and permissions SHALL remain unchanged.

#### Scenario: Supported Grafana serves long-running inference
- **WHEN** Grafana 13.4 or later serves a marked operation
- **THEN** Grafana SHALL omit its 60-second route timeout for unary and streaming requests, while the Gateway's inference budget and any shorter incoming deadline still apply
- **AND** unmarked operations SHALL retain their existing host policy

#### Scenario: Older Grafana ignores the extension
- **WHEN** an older Grafana version that can serve the Gateway routes receives a marked request
- **THEN** it SHALL still apply its 60-second route timeout

#### Scenario: Test host models the operation opt-out
- **WHEN** tests enable manifest-driven deadline selection together with the test host's route deadline
- **THEN** the host SHALL skip adding that deadline only for operations marked with Boolean true in the generated manifest
- **AND** command tests SHALL observe a marked stream's terminal event beyond the simulated deadline and an unmarked operation canceled by it
- **AND** the test host SHALL still support applying the configured deadline to all forwarded routes without the opt-in

#### Scenario: Verify Grafana behavior separately
- **WHEN** the compatibility claim is validated on a real host
- **THEN** the smoke test SHALL use tagged Grafana 13.4.0 or later and verify that a marked stream beyond 60 seconds reaches its terminal event while a bounded operation retains the host deadline
- **AND** the test host SHALL NOT be cited as proof of Grafana deadline handling or restart behavior

#### Scenario: Deployment guidance describes interruption
- **WHEN** operator documentation describes long-running requests
- **THEN** it SHALL explain that a Grafana or proxy restart can still interrupt an in-progress request
