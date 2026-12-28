## MODIFIED Requirements

### Requirement: Messages route on the plugin route table

The Gateway SHALL serve the Anthropic Messages API as `POST v1/messages` under
`namespaces/{namespace}/` and `namespaces/{namespace}/modelcatalogs/{name}/`.
The namespace route SHALL use the `anthropic_messages` telemetry label and the
catalog route SHALL use `catalog_anthropic_messages`. Both SHALL use an
Anthropic host-error writer. The catalog route SHALL use the shared parent
catalog validation and catalog access decision, and declare `get` access on
`ModelCatalog/messages`, granted by `aigateway:modelinvoker`. A
client SHALL address it by using `/apis/<group>/<version>/namespaces/<namespace>`
as the Anthropic base URL. Any query string, including `?beta=true`, and the
`anthropic-version` and `anthropic-beta` headers SHALL be accepted and SHALL NOT
change the result, except for the fine-grained tool streaming beta described
below. Another method or path SHALL NOT reach the adapter.

#### Scenario: Official client addresses the namespaced route
- **WHEN** an official Anthropic client uses the namespaced API prefix as its base URL and creates a message
- **THEN** its request reaches the registered handler through the shared host access decision, runtime and telemetry

#### Scenario: Catalog client
- **WHEN** an authorized client uses the named catalog's prefix as its base URL
- **THEN** Messages requests use only that catalog's models and decrypted provider keys, with the canonical catalog model ID in unary and streamed responses
- **AND** an unknown model or catalog fails without calling a provider

#### Scenario: Beta query and headers
- **WHEN** a request targets `v1/messages?beta=true` with an unrelated `anthropic-beta` value and an `anthropic-version` header
- **THEN** the adapter serves it exactly as it would without them

#### Scenario: Wrong method or media type
- **WHEN** a request uses a method other than `POST`, a non-JSON content type, or a content encoding
- **THEN** the adapter returns a fixed Anthropic error document with status 405, 415 or 400 respectively, and no model is selected or called

## ADDED Requirements

### Requirement: Client tool input streaming

For streaming Messages requests to Anthropic, the adapter SHALL enable eager
input streaming only for tools that opt in. A tool's explicit
`eager_input_streaming` boolean SHALL override the default from the
`fine-grained-tool-streaming-2025-05-14` token in `anthropic-beta`. The adapter
SHALL NOT forward the caller's beta headers or apply this setting to unary
requests or other targets.

#### Scenario: Ordinary Read tool
- **WHEN** a streaming request declares Read without either opt-in
- **THEN** the native tool omits `eager_input_streaming`

#### Scenario: Individual tool preferences
- **WHEN** one tool opts in and another opts out
- **THEN** only the first native tool carries `eager_input_streaming: true`

#### Scenario: Beta default
- **WHEN** the exact token appears among comma-separated or repeated beta headers
- **THEN** tools with an omitted or null setting opt in and an explicit false still opts out
