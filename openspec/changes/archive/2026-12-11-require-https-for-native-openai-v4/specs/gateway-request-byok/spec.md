# Spec Delta

## MODIFIED Requirements

### Requirement: Request account endpoints
Direct Anthropic and OpenAI `baseURL` values SHALL follow stack-catalog custom endpoint rules; native OpenAI SHALL use HTTPS. Decoding SHALL apply URL form, provider and list checks without DNS to all direct accounts, including unused ones. Failure SHALL use the BYOK credentials category before I/O without echoing the URL. Unset or native-default `baseURL` SHALL use the native endpoint. Vertex SHALL refuse a nonempty `baseURL`, even when listed.

#### Scenario: Bedrock account endpoint
- **WHEN** a supplied Bedrock account has a `baseURL`
- **THEN** it SHALL be evaluated under gateway-custom-endpoints against the derived regional native endpoint only, not the custom list

#### Scenario: Listed endpoint
- **WHEN** an Anthropic account sets a `baseURL` the list holds
- **THEN** the attempt SHALL send only that account's key to that endpoint

#### Scenario: Unlisted endpoint
- **WHEN** any supplied account on a provider that supports custom endpoints sets an unlisted custom `baseURL`, such as `https://169.254.169.254` or `http://llm.example.com`
- **THEN** the call SHALL fail with the BYOK credentials document before any provider request, and the response SHALL NOT contain the URL

#### Scenario: Listed native OpenAI HTTPS endpoint
- **WHEN** a selected OpenAI account sets a valid HTTPS `baseURL` held by the list
- **THEN** the attempt SHALL use the shared model client and send only that account's key to that endpoint

#### Scenario: Plaintext OpenAI account is unused
- **WHEN** a call supplies an OpenAI account with an `http://` base URL even though it selects another provider and the URL matches the list
- **THEN** the entire call SHALL fail with the BYOK credentials document and zero provider requests
- **AND** the response SHALL NOT contain the URL or credentials

#### Scenario: Explicit native endpoint
- **WHEN** an OpenAI account sets `baseURL: https://API.openai.com/v1/` and the list is empty
- **THEN** the account SHALL count as having no `baseURL` and reach the native endpoint
