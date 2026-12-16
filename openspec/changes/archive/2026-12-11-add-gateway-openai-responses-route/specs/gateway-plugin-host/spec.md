## MODIFIED Requirements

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

### Requirement: Route table matches the manifest
The production route table SHALL declare exactly the method and path pairs of the committed manifest's custom routes. A request that matches no entry, including another method on a declared path, SHALL perform no access decision, discovery, selection or provider work, and SHALL be labeled unmatched.

#### Scenario: Production table and manifest agree
- **WHEN** the production route table is compared with the committed manifest
- **THEN** both SHALL contain only `GET config`, `POST language-model`, `POST v1/chat/completions`, `POST v1/messages` and `POST v1/responses` under `namespaces/{namespace}/`, and `GET config`, `GET v1/models`, `POST language-model`, `POST v1/messages`, `POST v1/chat/completions`, `POST v1/responses`, `POST health` and `POST available-models` under `namespaces/{namespace}/modelcatalogs/{name}/`

#### Scenario: Undeclared path or method
- **WHEN** a request targets another path under the route prefix, or a declared path with another method, including `HEAD` on either `config` route or on `v1/models`, or `GET` or `HEAD` on `health` or `available-models`
- **THEN** no catalog, selection or provider call SHALL occur, and the response SHALL NOT be a Gateway error document
