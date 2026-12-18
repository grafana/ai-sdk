## MODIFIED Requirements

### Requirement: Model list route on catalog routes

The Gateway SHALL serve `GET v1/models` under
`namespaces/{namespace}/modelcatalogs/{name}/`. A request with an
`anthropic-version` header SHALL receive the Anthropic List Models format; a
request without it SHALL receive the OpenAI List Models format. The header name
is case-insensitive, and the Gateway SHALL NOT validate its value. A successful
response SHALL include `Vary: Anthropic-Version` and `Cache-Control: no-store`.
The route SHALL use the `catalog_anthropic_models`
telemetry label and an Anthropic host-error writer, the shared parent catalog
validation and catalog access decision, and declare `get` access on
`ModelCatalog/config`, the check catalog discovery declares, granted by
`aigateway:modelinvoker`. The namespace routes SHALL NOT serve it. The route
SHALL list through the same stack-catalog listing as catalog `config`, so the
listed IDs, the provider inventory admission and the 30-second inventory cache
are those of catalog discovery, and the route SHALL start no provider listing of
its own. A refused caller SHALL get the permission document before anything is
listed.

#### Scenario: Claude Code discovery request
- **WHEN** an authorized caller sends `anthropic-version` and requests `GET v1/models?limit=1000` on a catalog with a model `team-model` that has the alias `team`
- **THEN** the response is `200` with `Content-Type: application/json` and `Cache-Control: no-store`, and its `data` holds one entry for `team` and one for `team-model`, in ascending ID order
- **AND** the request for that canonical path is not redirected, and the request calls no provider unless catalog discovery would

#### Scenario: Catalog serves unlisted models
- **WHEN** the catalog has a `serveAllModels` provider whose inventory adds eligible qualified selectors
- **THEN** the list contains the IDs catalog `config` lists, plus one entry for each alias, within the same budgets, and a warm inventory cache serves both routes without another provider request
- **AND** an unavailable provider leaves the configured IDs in the list, without upstream error details

#### Scenario: No client filter
- **WHEN** the catalog serves an ID that contains neither `claude` nor `anthropic`
- **THEN** the list still contains it; a client that filters entries applies its own rule

#### Scenario: Empty catalog
- **WHEN** an authorized caller sends `anthropic-version` to a valid catalog with no listed models and no provider serving unlisted models
- **THEN** the response is `200` with `{"data":[],"first_id":null,"has_more":false,"last_id":null}`

#### Scenario: Refused caller, missing parent or failed catalog
- **WHEN** the caller is refused, the parent catalog is missing or mismatched, or the stored catalog fails its checks or lacks a provider credential
- **THEN** the response is a fixed Anthropic error document with status 403, 500 or 424 respectively, naming no provider and echoing no key, and nothing is listed for a refused caller

#### Scenario: Wrong method
- **WHEN** a request uses `HEAD` on the route
- **THEN** the response is `405` with `Allow: GET`, and nothing is listed

#### Scenario: Listing fails or panics
- **WHEN** the listing panics or fails for a reason other than the stored catalog's checks
- **THEN** the response is the fixed `500` `api_error` document with `Cache-Control: no-store`, naming no provider

#### Scenario: Catalog larger than one page of the client
- **WHEN** the catalog serves more than 1,000 IDs, aliases included, and an Anthropic client requests `limit=1000` with `anthropic-version`
- **THEN** the response holds the first 1,000 entries in ID order with `has_more` true, and guidance says that a client that does not follow `has_more` misses the rest

### Requirement: Anthropic List Models entries and pagination

In the Anthropic format, each entry SHALL carry the fields the Anthropic API returns for a model: `type`
`model`, `id`, `display_name`, `created_at`, `lifecycle`, `capabilities`, `line`,
`max_input_tokens`, `max_tokens`, `deprecated_at` and `retires_at`, plus
`description` when the catalog has one. The Gateway does not hold release dates,
capabilities, limits or retirement schedules, so it SHALL report `created_at` as
the epoch `1970-01-01T00:00:00Z` that the API allows for an unknown release date,
`lifecycle` as `active`, and the other fields as `null`. A canonical entry's
`display_name` SHALL be the model's name, or its ID when it has none, and an
alias entry SHALL use the alias as its `display_name`. Aliases SHALL be separate
entries that carry the model's description.

The response SHALL carry `data`, `first_id`, `has_more` and `last_id`, and SHALL
accept `limit`, `after_id` and `before_id`. `limit` SHALL default to 20 and range
from 1 to 1000. Entries SHALL be ordered by ascending ID. `after_id` SHALL return
the page of entries whose ID sorts after it, `before_id` the page that ends
immediately before it, and a cursor ID absent from the list SHALL position the page
in the same order. `first_id` and `last_id` SHALL be the first and last ID of
`data`, `null` when it is empty, and `has_more` SHALL report whether entries remain
in the direction of the request. A `limit` that is not an integer from 1 to 1000, a
request that carries both cursors, and a query that does not parse SHALL fail with
the fixed `invalid_request_error` document and no listing. Other query parameters, including `lifecycle`, and other headers, including
`anthropic-workspace-id`, SHALL be accepted and SHALL NOT change the result.

#### Scenario: Entry shape
- **WHEN** a catalog model named `Team model` with a description and the alias `team` is listed
- **THEN** the `team-model` entry has `display_name` `Team model`, the `team` entry has `display_name` `team`, both carry the description, `created_at` is the epoch, `lifecycle` is `active` and the remaining Anthropic fields are `null`

#### Scenario: Limit
- **WHEN** the catalog serves 30 IDs and a request sets `limit=3`, omits `limit`, or sets `limit=0` or `limit=1001`
- **THEN** the responses hold 3 entries with `has_more` true, 20 entries with `has_more` true, and a fixed `400`, with no listing for the last

#### Scenario: Paging forward and backward
- **WHEN** a client pages with `limit=2` and `last_id` as the next `after_id`, or with `first_id` as the next `before_id`
- **THEN** it visits every entry once in the corresponding direction, and `has_more` is false on the last page
- **AND** the pinned official Anthropic Go client pages the same way

#### Scenario: Recorded differences from the Anthropic API
- **WHEN** a client compares this list with Anthropic's List Models API
- **THEN** the list is ordered by ID rather than by release date, reports no capabilities, limits or lifecycle changes, ignores the `lifecycle` filter, the `anthropic-version` value and the `anthropic-workspace-id` header, accepts an unknown cursor ID, rejects an out-of-range `limit` and both cursors together with a fixed `400`, adds `description`, and lists aliases as entries
- **AND** Anthropic's handling of an out-of-range `limit` and of an unknown cursor is not verified, and errors carry no `request_id`

## ADDED Requirements

### Requirement: OpenAI List Models entries

The OpenAI response SHALL be a JSON object with `object: "list"` and a `data`
array. The array SHALL contain the full effective catalog listing in ascending
ID order, including an entry for each alias. Each entry SHALL contain `id`,
`object: "model"`, `created: 0` (unknown Unix creation time), and
`owned_by: "grafana-ai-gateway"`. The response SHALL NOT include pagination
fields and the route SHALL ignore query parameters in this format.

#### Scenario: OpenAI SDK listing
- **WHEN** an authorized OpenAI SDK client lists models without an `anthropic-version` header
- **THEN** it reads the configured IDs, aliases and eligible discovered IDs from one OpenAI list, without following pagination

#### Scenario: Pagination is ignored in OpenAI format
- **WHEN** a request without `anthropic-version` includes Anthropic pagination parameters
- **THEN** the response still contains all effective catalog IDs, with no pagination fields

#### Scenario: Empty OpenAI list
- **WHEN** a request without `anthropic-version` targets an accessible catalog with no effective model IDs
- **THEN** the response is `200` with `{"object":"list","data":[]}`
