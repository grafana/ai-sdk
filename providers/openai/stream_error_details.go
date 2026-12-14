package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/grafana/ai-sdk/internal/streamerror"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v3/responses"
)

func lateOpenAIStreamEventError(event responses.ResponseStreamEventUnion, requestBody responses.ResponseNewParams, response *http.Response) (*provider.APICallError, bool) {
	raw := json.RawMessage(event.RawJSON())
	opts, _ := openAIStreamErrorOptions(raw, event.Type, requestBody, response)
	return classifyLateOpenAIStreamError(raw, event.Type, opts)
}

func classifyLateOpenAIStreamError(raw json.RawMessage, eventType string, opts provider.APICallErrorOptions) (*provider.APICallError, bool) {
	details, err := normalizedOpenAIStreamError(raw, eventType)
	if err != nil {
		if opts.Message == "" {
			opts.Message = "openai: malformed stream error event"
		}
		opts.Stream = &provider.StreamErrorDetails{Origin: provider.StreamErrorDecode}
		opts.Cause = err
		return provider.NewAPICallError(opts), false
	}
	if details == nil {
		return nil, true
	}
	if opts.Message == "" {
		opts.Message = details.Message
		opts.Data = raw
		opts.ResponseBody = string(raw)
	}
	opts.Stream = details
	return provider.NewAPICallError(opts), true
}

func normalizedOpenAIStreamError(raw json.RawMessage, eventType string) (*provider.StreamErrorDetails, error) {
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nil, fmt.Errorf("openai: decoding stream error event: %w", err)
	}
	selected := streamerror.SelectFields(frame, "type", "sequence_number")
	var payload map[string]json.RawMessage
	var nested, failed bool
	switch {
	case eventType == "response.failed":
		failed = true
		var response map[string]json.RawMessage
		if err := json.Unmarshal(frame["response"], &response); err != nil || response == nil {
			return nil, errors.New("openai: invalid failed response event")
		}
		if rawError := response["error"]; len(rawError) == 0 || string(rawError) == "null" {
			return nil, nil
		} else if err := json.Unmarshal(rawError, &payload); err != nil || payload == nil {
			return nil, errors.New("openai: invalid failed response error")
		}
		payload = streamerror.SelectFields(payload, "message", "code")
		selectedResponse := streamerror.SelectFields(response, "incomplete_details", "service_tier")
		selectedResponse["error"], _ = json.Marshal(payload)
		selected["response"], _ = json.Marshal(selectedResponse)
	case len(frame["error"]) != 0 && string(frame["error"]) != "null":
		nested = true
		if err := json.Unmarshal(frame["error"], &payload); err != nil || payload == nil {
			return nil, errors.New("openai: invalid nested stream error")
		}
		payload = streamerror.SelectFields(payload, "message", "type", "code", "param")
		selected["error"], _ = json.Marshal(payload)
	default:
		payload = streamerror.SelectFields(frame, "type", "message", "code", "param")
		selected = streamerror.SelectFields(frame, "type", "sequence_number", "message", "code", "param")
	}

	wire, _ := json.Marshal(payload)
	var errorPayload struct {
		streamerror.Payload
		Param *string `json:"param"`
	}
	if err := json.Unmarshal(wire, &errorPayload); err != nil || !errorPayload.Valid() ||
		(nested && string(frame["type"]) == `"error"` && errorPayload.Type == nil) {
		return nil, errors.New("openai: invalid stream error payload")
	}
	if failed {
		errorPayload.Type = new("response.failed")
	}
	var code any
	if len(errorPayload.Code) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(errorPayload.Code))
		decoder.UseNumber()
		_ = decoder.Decode(&code)
	}
	var kind string
	if errorPayload.Type != nil {
		kind = *errorPayload.Type
	}
	status := openAIStreamErrorStatus(code, kind)
	retryable := code != "insufficient_quota" && kind != "insufficient_quota" && (status == 408 || status == 409 || status == 429 || status >= 500)
	data, _ := json.Marshal(selected)
	return errorPayload.Details(data, status, &retryable), nil
}
