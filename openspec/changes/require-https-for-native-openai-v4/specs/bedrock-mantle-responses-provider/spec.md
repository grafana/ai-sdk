# Spec Delta

## ADDED Requirements

### Requirement: Mantle Go SDK type compatibility

Mantle `Config` and `TokenProvider` SHALL alias `github.com/openai/openai-go/v4/bedrock` types, and `NewResponses` SHALL accept `github.com/openai/openai-go/v4/option.RequestOption`. These types do not change the Mantle routing or authentication requirements.

#### Scenario: Compose a model with the current SDK
- **WHEN** a consumer supplies a v4 Bedrock configuration or token provider and v4 request options
- **THEN** the Mantle constructor SHALL accept those types directly without an adapter for older SDK majors
