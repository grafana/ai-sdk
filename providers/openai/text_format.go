package openai

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

// OpenAIResponsesTextFormatType identifies a Responses output format.
type OpenAIResponsesTextFormatType string

const (
	// OpenAIResponsesTextFormatText selects plain text output.
	OpenAIResponsesTextFormatText OpenAIResponsesTextFormatType = "text"
	// OpenAIResponsesTextFormatJSONSchema selects JSON schema output.
	OpenAIResponsesTextFormatJSONSchema OpenAIResponsesTextFormatType = "json_schema"
)

// OpenAIResponsesTextFormat configures an initial or positioned output format.
// JSON schema formats require Name and an object Schema. Strict and Description
// remain omitted when nil; StrictJSONSchema does not default this format's Strict.
type OpenAIResponsesTextFormat struct {
	Type        OpenAIResponsesTextFormatType `json:"type"`
	Name        string                        `json:"name,omitempty"`
	Schema      json.RawMessage               `json:"schema,omitempty"`
	Description *string                       `json:"description,omitempty"`
	Strict      *bool                         `json:"strict,omitempty"`
}

var textFormatName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func normalizeTextFormat(format OpenAIResponsesTextFormat) (responses.ResponseFormatTextConfigUnionParam, []provider.Warning, error) {
	empty := responses.ResponseFormatTextConfigUnionParam{}
	switch format.Type {
	case OpenAIResponsesTextFormatText:
		return responses.ResponseFormatTextConfigUnionParam{OfText: &shared.ResponseFormatTextParam{}}, nil, nil
	case OpenAIResponsesTextFormatJSONSchema:
		if !textFormatName.MatchString(format.Name) {
			return empty, nil, fmt.Errorf("invalid json schema format name %q", format.Name)
		}
		var schema map[string]json.RawMessage
		if err := json.Unmarshal(format.Schema, &schema); err != nil || schema == nil {
			return empty, nil, fmt.Errorf("json schema format requires an object schema")
		}
		normalized, warnings, err := normalizeOpenAIJSONSchema(format.Schema)
		if err != nil {
			return empty, nil, err
		}
		cfg := responses.ResponseFormatTextJSONSchemaConfigParam{Name: format.Name, Schema: normalized}
		if format.Description != nil {
			cfg.Description = param.NewOpt(*format.Description)
		}
		if format.Strict != nil {
			cfg.Strict = param.NewOpt(*format.Strict)
		}
		return responses.ResponseFormatTextConfigUnionParam{OfJSONSchema: &cfg}, warnings, nil
	default:
		return empty, nil, fmt.Errorf("invalid text format type %q", format.Type)
	}
}
