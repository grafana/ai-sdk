# gateway-custom-endpoints Specification

## Purpose
Lets customers point stack-catalog providers and request accounts at provider endpoints other than the native ones, but only at endpoints the operator lists, so a customer can't make the Gateway connect to an arbitrary destination.

## Requirements

### Requirement: Custom endpoint list setting
The `custom_endpoints` setting SHALL accept comma-separated base URLs, each absolute, `http` or `https`, with an ASCII host and no userinfo, query, fragment, wildcard, backslash, or path segment that decodes to `.`, `..` or a value containing `/`, `\`, `%` or `;`. An unset or empty setting SHALL allow no custom endpoint. Empty, duplicate after normalization or invalid entries SHALL fail startup with a reason naming the setting, without echoing the value.

#### Scenario: Valid list
- **WHEN** the setting is `https://llm.corp.example/v1, http://10.20.0.5:8080`
- **THEN** the Gateway SHALL start with both entries

#### Scenario: Invalid entry
- **WHEN** an entry is `https://user:secret@llm.example`, `https://*.example.com`, `https://llm.example/v1?x=1`, an empty item, or a duplicate such as `https://LLM.example/v1/` next to `https://llm.example/v1`
- **THEN** startup SHALL fail with a reason naming the setting, and the reason SHALL NOT contain the entry

#### Scenario: No list
- **WHEN** the setting is unset
- **THEN** every custom endpoint SHALL be refused, and native endpoints SHALL keep working

### Requirement: Custom endpoint matching
A supported stack-catalog or BYOK custom endpoint SHALL be allowed when it matches the list and satisfies its provider's rules. Native `openai` SHALL use HTTPS. Scheme and host SHALL match case-insensitively; the port SHALL match as written, with an omitted port matching only another omitted port. Ignoring one trailing `/`, the path SHALL equal the entry's path or continue it after a `/`. Matching SHALL be a string comparison without DNS or a connection.

#### Scenario: Path prefix on a segment boundary
- **WHEN** the list holds `https://llm.corp.example/v1`
- **THEN** `https://llm.corp.example/v1`, `https://LLM.corp.example/v1/` and `https://llm.corp.example/v1/team` SHALL match, and `https://llm.corp.example/v10`, `https://llm.corp.example/` and `https://llm.corp.example` SHALL NOT

#### Scenario: Scheme and port are exact
- **WHEN** the list holds `https://llm.corp.example`
- **THEN** `http://llm.corp.example`, `https://llm.corp.example:443` and `https://llm.corp.example:8443` SHALL NOT match, and `https://llm.corp.example/any/path` SHALL match

#### Scenario: Plain HTTP only when listed
- **WHEN** the list holds `http://10.20.0.5:8080` and the provider otherwise permits HTTP, such as direct `anthropic` or `openai-compatible`
- **THEN** `http://10.20.0.5:8080/v1` SHALL match, and `https://10.20.0.5:8080` SHALL NOT

#### Scenario: Native OpenAI cannot use a listed plaintext endpoint
- **WHEN** a stack-catalog `openai` provider or native OpenAI request account sets an `http://` base URL, including a listed loopback address
- **THEN** it SHALL be refused before any provider request regardless of the list, without echoing the URL or credentials

#### Scenario: Other names for a listed address
- **WHEN** the list holds `https://llm.corp.example` and an endpoint uses another name or the IP address of the same host
- **THEN** it SHALL NOT match

#### Scenario: Dot segments and encoded separators
- **WHEN** an endpoint's path holds a backslash or a segment that decodes to `.`, `..` or a value containing `/`, `\\`, `%` or `;`, such as `https://llm.corp.example/v1/../admin`, `.../v1/..%2fadmin`, `.../v1/..%5cadmin`, `.../v1/%252e%252e/admin` or `.../v1/..;/admin`
- **THEN** it SHALL be refused as malformed, whatever the list holds, because the provider SDKs decode the path and resolve dot segments when they join their own path, and some servers strip `;` path parameters before resolving them

#### Scenario: Non-ASCII host
- **WHEN** an endpoint's host holds a non-ASCII character, even one that lowercases to a listed ASCII host
- **THEN** it SHALL be refused as malformed

#### Scenario: Accepted endpoint is the destination
- **WHEN** the list and provider endpoint rules accept an endpoint for an `anthropic`, `openai` or `openai-compatible` provider
- **THEN** the provider SHALL send its request to the entry's scheme, host and port, under the entry's path

### Requirement: Native default counts as unset
A stack-catalog provider's or request account's `baseURL` that equals its provider type's native endpoint, with scheme and host compared case-insensitively and one trailing `/` ignored, SHALL count as unset. It SHALL need no entry, and any other form, such as an added port or path, SHALL be a custom endpoint.

#### Scenario: Explicit native endpoint without a list
- **WHEN** the setting is unset and an `openai` provider or account sets `baseURL: https://API.openai.com/v1/`
- **THEN** it SHALL be accepted and SHALL reach the native endpoint, as without `baseURL`

#### Scenario: Native host with another path
- **WHEN** an `openai` account sets `baseURL: https://api.openai.com/v2` and the list doesn't hold it
- **THEN** it SHALL be refused as an unlisted custom endpoint

### Requirement: Where the list is checked
Stack-catalog admission, each stack-catalog request and BYOK decoding SHALL check the list and provider endpoint rules for every supported custom `baseURL`, including unused BYOK providers. Refusals SHALL name at most the field path, never the URL. Before any provider request, admission SHALL refuse with 400, runtime SHALL return the catalog configuration error, and BYOK decoding SHALL return the BYOK credentials error.

#### Scenario: Unlisted endpoint at admission
- **WHEN** a writer saves a catalog provider with an unlisted `baseURL`
- **THEN** the write SHALL be refused with 400 and a reason naming `providers.<name>.baseURL`, without the URL

#### Scenario: Entry removed after the catalog was saved
- **WHEN** a stored catalog's endpoint was listed when saved and the operator removes its entry and restarts the Gateway
- **THEN** every call to that catalog's models SHALL fail with the catalog configuration document, with zero provider requests

#### Scenario: Native OpenAI catalog still contains a previously accepted HTTP URL
- **WHEN** an existing or newly submitted stack catalog configures native `openai` with a listed HTTP endpoint
- **THEN** admission SHALL reject the write with 400 and a reason naming `providers.<name>.baseURL`
- **AND** using the stored catalog SHALL return the catalog configuration error even if the affected provider is not selected
- **AND** neither outcome SHALL trigger provider I/O or echo the URL

#### Scenario: Unlisted request account endpoint
- **WHEN** a BYOK call's account that supports endpoint overrides, used or not, sets an unlisted custom `baseURL`
- **THEN** the call SHALL fail with the BYOK credentials document, without the URL and with zero provider requests

### Requirement: Connections to custom endpoints
A custom endpoint accepted by the list and provider rules SHALL be reached through the shared model HTTP client, with its proxy settings, response bounds and redirect refusal. The operator catalog SHALL keep its own endpoint rules and SHALL NOT be checked against the list.

#### Scenario: Listed endpoint
- **WHEN** a stack-catalog provider or request account that supports custom endpoints uses a permitted `baseURL`, including a listed HTTPS endpoint for native OpenAI
- **THEN** its requests SHALL go to that endpoint with only its own key, through the shared model client

#### Scenario: Operator catalog endpoint
- **WHEN** the operator catalog has a provider that permits HTTP with `baseURL: http://10.0.0.5:8080` and the list is empty
- **THEN** operator-catalog calls SHALL keep reaching it

### Requirement: Custom endpoint documentation
`ai-gateway/README.md` SHALL describe the setting, its format and matching rules, and the errors at each check. Operators SHALL be told to list only endpoints they control or vendors whose DNS they trust, because whoever controls a listed hostname's DNS controls the destination. The documentation SHALL state that in `cloud` mode any user or service account can use a listed endpoint through a BYOK provider that accepts endpoint overrides.

#### Scenario: Operator reads the guidance
- **WHEN** an operator reads the custom endpoints section and the settings table
- **THEN** they SHALL find each of these points, including that a Bedrock request account accepts only its derived regional native endpoint even when other endpoints are listed
- **AND** the guidance SHALL explain that native `openai` requires HTTPS even when a plaintext endpoint is listed, and that existing native OpenAI HTTP configurations must use a trusted HTTPS endpoint

### Requirement: Custom endpoint evidence
Each rule SHALL have Go tests that need no external network. End-to-end tests SHALL prove a listed HTTPS endpoint works for a native OpenAI stack catalog, disallowed endpoints are refused at admission, and the operator catalog's plain-HTTP endpoint still works for a provider permitted to use HTTP. Request account endpoints SHALL be proven through the built plugin in `cloud` mode with both registered clients.

#### Scenario: End-to-end listed endpoint
- **WHEN** the e2e suite runs with an e2e-only entry for the fake provider's HTTPS listener
- **THEN** a native OpenAI stack-catalog call to it SHALL succeed, and saving an endpoint outside the entry SHALL be refused

### Requirement: Bedrock request endpoints are regional only
A Bedrock request account SHALL use the native regional HTTPS authority for its resolved signing region. No configured, ambient or custom endpoint SHALL be eligible.

#### Scenario: Bedrock native-equivalent endpoint
- **WHEN** a Bedrock request account resolves to `us-west-2` and supplies `https://BEDROCK-RUNTIME.us-west-2.amazonaws.com/`
- **THEN** the existing URL form and native equality rules SHALL treat the value as unset without consulting the list; the attempt SHALL use only the derived regional authority and `us-west-2` signing scope
- **AND** an empty, null or omitted `baseURL` SHALL have the same behavior

#### Scenario: Bedrock baseURL override
- **WHEN** any supplied Bedrock request account, even if unused, supplies a malformed `baseURL` or an endpoint that differs from the derived native endpoint, including another region, extra path or port, HTTP or a listed proxy
- **THEN** the Gateway SHALL return the existing BYOK credentials error before provider I/O regardless of the list, without looking up or echoing the URL

#### Scenario: Custom URLs for other providers are unchanged
- **WHEN** the same BYOK map supplies an Anthropic or OpenAI account with a `baseURL`
- **THEN** the current native-default and custom endpoint matching rules SHALL still apply to that account, even if it is unused
