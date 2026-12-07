# Spec Delta

## MODIFIED Requirements

### Requirement: Native default counts as unset
A stack-catalog provider's or request account's `baseURL` that equals its provider type's native endpoint, with scheme and host compared case-insensitively and one trailing `/` ignored, SHALL count as unset. It SHALL need no entry, and any other form, such as an added port or path, SHALL be a custom endpoint.

#### Scenario: Explicit native endpoint without a list
- **WHEN** the setting is unset and an `openai` provider or account sets `baseURL: https://API.openai.com/v1/`
- **THEN** it SHALL be accepted and SHALL reach the native endpoint, as without `baseURL`

#### Scenario: Native host with another path
- **WHEN** an `openai` account sets `baseURL: https://api.openai.com/v2` and the list doesn't hold it
- **THEN** it SHALL be refused as an unlisted custom endpoint

### Requirement: Where the list is checked
The list SHALL be checked at stack-catalog admission, on every stack-catalog request and when BYOK controls are decoded, for every provider or account that supports a custom `baseURL`, including unused BYOK providers. A refusal SHALL name at most the field path, never the URL. Admission SHALL refuse with 400, a stack-catalog request SHALL fail with the catalog configuration category, and BYOK decoding SHALL fail with the BYOK credentials category, each before any provider request.

#### Scenario: Unlisted endpoint at admission
- **WHEN** a writer saves a catalog provider with an unlisted `baseURL`
- **THEN** the write SHALL be refused with 400 and a reason naming `providers.<name>.baseURL`, without the URL

#### Scenario: Entry removed after the catalog was saved
- **WHEN** a stored catalog's endpoint was listed when saved and the operator removes its entry and restarts the Gateway
- **THEN** every call to that catalog's models SHALL fail with the catalog configuration document, with zero provider requests

#### Scenario: Unlisted request account endpoint
- **WHEN** a BYOK call's account that supports endpoint overrides, used or not, sets an unlisted custom `baseURL`
- **THEN** the call SHALL fail with the BYOK credentials document, without the URL and with zero provider requests

### Requirement: Custom endpoint documentation
`ai-gateway/README.md` SHALL describe the setting, its format and matching rules, the errors at each check, and that a listed endpoint is trusted: operators SHALL be told to list only endpoints they control or vendors whose DNS they trust, because whoever controls a listed hostname's DNS controls the destination, and that in `cloud` mode any user or service account can use a listed endpoint through a BYOK provider that accepts endpoint overrides.

#### Scenario: Operator reads the guidance
- **WHEN** an operator reads the custom endpoints section and the settings table
- **THEN** they SHALL find each of these points, including that a Bedrock request account accepts only its derived regional native endpoint even when other endpoints are listed

## ADDED Requirements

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
