## MODIFIED Requirements

### Requirement: Responses request subset
The codec SHALL accept a `POST /v1/responses` JSON body with only these fields: `model`, `input`, `stream`, `tools`, `tool_choice`, `parallel_tool_calls`, `reasoning`, `text`, `max_output_tokens`, `temperature` (0 to 2), `top_p` (0 to 1), `store` (required, `false`, because OpenAI clients treat an absent `store` as `true` and replay items by reference, which the codec refuses), `include` (only `reasoning.encrypted_content`), `prompt_cache_key` and `client_metadata`. It SHALL refuse any other field with a fixed `400` error document and SHALL NOT drop a field silently. A refusal because `store` is absent or `true` SHALL set `param` to `store`; every other refusal SHALL leave `param` null. The package SHALL export `WriteError` so a host can write the same envelope for `401` and `413`.

#### Scenario: Codex request fields
- **WHEN** a request carries `store: false`, `include: ["reasoning.encrypted_content"]`, `prompt_cache_key` and `client_metadata`
- **THEN** the codec SHALL accept it
- **AND** `prompt_cache_key` and `client_metadata` SHALL NOT change the provider call

#### Scenario: Refused fields
- **WHEN** a request carries `previous_response_id`, `store: true`, `instructions` or any other unlisted field
- **THEN** the codec SHALL respond `400` with the fixed `invalid_request` document and SHALL NOT call a provider

#### Scenario: Output token limit
- **WHEN** a request supplies `max_output_tokens` as an integer between 1 and 2147483647 inclusive
- **THEN** the codec SHALL pass the same limit in the provider call options
- **AND** the codec SHALL leave the override unset when the field is omitted or `null`
- **AND** an out-of-range integer or a non-integer value other than `null` SHALL receive the fixed `400` error document with a null `param`, without a provider call
