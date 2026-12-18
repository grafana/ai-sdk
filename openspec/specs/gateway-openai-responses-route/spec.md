# gateway-openai-responses-route Specification

## Purpose
The Gateway plugin serves the inbound OpenAI Responses API on the namespace and model catalog routes, using the Responses codec and the shared execution runtime, so that Codex and the official OpenAI SDKs can call a configured catalog with Grafana credentials.

## Requirements

### Requirement: Responses routes

The Gateway SHALL serve the Responses codec on `POST namespaces/{namespace}/v1/responses` and on `POST namespaces/{namespace}/modelcatalogs/{name}/v1/responses`. The handler SHALL receive the codec's path whatever namespace or catalog the request names.

#### Scenario: Namespace route serves a streamed turn
- **WHEN** an accepted caller posts a valid Responses request with `store: false` and `stream: true` to the namespace route
- **THEN** the response SHALL be an event stream that ends in `response.completed`, `response.incomplete` or `response.failed`, and the request observation SHALL carry the namespace route's label

#### Scenario: Wrong method
- **WHEN** a request uses `GET`, `HEAD` or `PUT` on either Responses path
- **THEN** the plugin SHALL NOT make an access decision, select a catalog or call a provider, and the response SHALL NOT be a Gateway error document

### Requirement: Responses host composition

Each Responses route SHALL get the host composition every route table entry gets: the access decision before the handler and request telemetry under a fixed label. The catalog route SHALL also get the catalog parent check and catalog access.

#### Scenario: Catalog route resolves the catalog
- **WHEN** an accepted caller posts a valid request to a catalog's Responses route
- **THEN** selection SHALL use the model catalog the path names after the parent check, and a catalog the caller cannot access SHALL be refused before the body is read

### Requirement: Responses host errors

The Responses adapter SHALL write a fixed Responses error document for every host-error category: permission as `403`, BYOK discovery unsupported as `400`, catalog configuration as `424`, and internal as `500`. Each document SHALL use the Responses envelope with no provider or request text. A refused caller SHALL get the permission document and the Gateway SHALL NOT read the request body.

#### Scenario: Refused caller
- **WHEN** access policy refuses a caller on either Responses route
- **THEN** the response SHALL be the Responses permission document, and the handler, the catalog and every provider SHALL NOT be called

#### Scenario: Invalid route parent
- **WHEN** the plugin receives a catalog route request with an absent or mismatched parent
- **THEN** the response SHALL be the internal `500` Responses error document before the plugin reads the body

#### Scenario: Catalog configuration failure
- **WHEN** the route resolves a matching catalog but its configuration is unusable, for example because its provider key is missing
- **THEN** the response SHALL be the catalog configuration `424` Responses error document

### Requirement: Inbound credentials stay inbound

The Gateway SHALL NOT send a Responses caller's `Authorization` header, bearer token or any other inbound credential to a provider. Provider calls SHALL use only the credentials the catalog configures.

#### Scenario: Bearer token never reaches the provider
- **WHEN** a caller posts a Responses request with a bearer token and a fake provider records the request it receives
- **THEN** the recorded provider request SHALL carry the provider's configured credential and SHALL NOT carry the caller's token or any other inbound credential header

### Requirement: Streaming and deadline limits

A streamed Responses turn SHALL flush each event as the codec writes it. A deadline the host sets on the route SHALL reach the codec as the request context's deadline. When the deadline passes or the caller cancels mid-stream, the stream MAY end without a terminal event, and the documentation SHALL say that a client may then resend the request. The route SHALL NOT claim to prevent such a resend.

#### Scenario: Events arrive incrementally
- **WHEN** a fake provider emits text deltas with a delay between them
- **THEN** the client SHALL receive each `response.output_text.delta` before the provider emits the next one

#### Scenario: Route deadline ends the stream
- **WHEN** a fake provider blocks past the route deadline during a streamed turn
- **THEN** the provider request SHALL be canceled, the plugin SHALL start no further attempt, and the guide SHALL name the 60 second plugin route limit and the resend that follows

### Requirement: Test host evidence

The route SHALL have tests through `ai-gateway/test/platformhost` that exercise the namespace and catalog routes with the official `openai-go` client, unary and streaming, a tool call and its continuation turn, a refused caller and a request that omits `store: false`. The scenarios SHALL use a fake provider backend, SHALL report as synthetic evidence, and SHALL NOT be presented as evidence of a real Codex client or a live provider.

#### Scenario: Official client completes a tool turn
- **WHEN** the official `openai-go` client sends a tool request and then its continuation through the test host
- **THEN** both turns SHALL end in `response.completed` and the client's accumulated response SHALL match the fake provider's output

#### Scenario: Missing store
- **WHEN** a request omits `store` or sets it to `true`
- **THEN** the response SHALL be a `400` Responses error document whose `param` is `store`

#### Scenario: Public route isolation
- **WHEN** the same host serves different configured model selections on the namespace and catalog Responses routes
- **THEN** the tests SHALL check the selected native request's model, credential and unary or streaming mode for each supported call
- **AND** the tests SHALL check that a caller refused by plugin policy, a request for a model available only on the other route, and a disallowed storage or request field cause no native request on either configured destination
