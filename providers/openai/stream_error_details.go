package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/grafana/ai-sdk/internal/streamerror"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/responses"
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
	var discriminator *string
	if tag, present := frame["type"]; present && (json.Unmarshal(tag, &discriminator) != nil || discriminator == nil) {
		return nil, errors.New("openai: invalid stream error event type")
	}
	if sequence := frame["sequence_number"]; len(sequence) != 0 {
		var number *float64
		if err := json.Unmarshal(sequence, &number); err != nil || number == nil {
			return nil, errors.New("openai: invalid error event sequence number")
		}
	}

	selected := streamerror.SelectFields(frame, "type", "sequence_number")
	if eventType == "response.failed" {
		return normalizedFailedResponse(frame["response"], selected)
	}
	tagged := discriminator != nil && *discriminator == "error"
	keys := []string{"message", "type", "code", "param"}
	if len(frame["error"]) != 0 && string(frame["error"]) != "null" {
		var nested map[string]json.RawMessage
		if json.Unmarshal(frame["error"], &nested) == nil && nested != nil {
			if payload, wire, err := decodeOpenAIErrorPayload(nested, keys...); err == nil &&
				(!tagged || payload.Type != nil) {
				selected["error"] = wire
				return openAIEventDetails(payload, selected), nil
			}
		}
	}
	payload, _, err := decodeOpenAIErrorPayload(frame, keys...)
	if err != nil {
		return nil, err
	}
	return openAIEventDetails(payload, streamerror.SelectFields(frame, "type", "sequence_number", "message", "code", "param")), nil
}

func normalizedFailedResponse(raw json.RawMessage, selected map[string]json.RawMessage) (*provider.StreamErrorDetails, error) {
	var response struct {
		Error             json.RawMessage `json:"error"`
		IncompleteDetails *struct {
			Reason *string `json:"reason"`
		} `json:"incomplete_details"`
		ServiceTier *string `json:"service_tier"`
	}
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &response) != nil ||
		(response.IncompleteDetails != nil && response.IncompleteDetails.Reason == nil) {
		return nil, errors.New("openai: invalid failed response event")
	}
	if len(response.Error) == 0 || string(response.Error) == "null" {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(response.Error, &fields); err != nil || fields == nil {
		return nil, errors.New("openai: invalid failed response error")
	}
	payload, wire, err := decodeOpenAIErrorPayload(fields, "message", "code")
	if err != nil {
		return nil, err
	}
	selectedResponse := map[string]any{"error": wire}
	var rawResponse map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawResponse)
	if _, ok := rawResponse["incomplete_details"]; ok {
		selectedResponse["incomplete_details"] = response.IncompleteDetails
	}
	if _, ok := rawResponse["service_tier"]; ok {
		selectedResponse["service_tier"] = response.ServiceTier
	}
	selected["response"], _ = json.Marshal(selectedResponse)
	payload.Type = new("response.failed")
	return openAIEventDetails(payload, selected), nil
}

func decodeOpenAIErrorPayload(fields map[string]json.RawMessage, keys ...string) (streamerror.Payload, json.RawMessage, error) {
	wire, _ := json.Marshal(streamerror.SelectFields(fields, keys...))
	var errorPayload struct {
		streamerror.Payload
		Param *string `json:"param"`
	}
	if err := json.Unmarshal(wire, &errorPayload); err != nil || !errorPayload.Valid() {
		return streamerror.Payload{}, nil, errors.New("openai: invalid stream error payload")
	}
	return errorPayload.Payload, wire, nil
}

func openAIEventDetails(payload streamerror.Payload, selected map[string]json.RawMessage) *provider.StreamErrorDetails {
	var code any
	if len(payload.Code) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(payload.Code))
		decoder.UseNumber()
		_ = decoder.Decode(&code)
	}
	var kind string
	if payload.Type != nil {
		kind = *payload.Type
	}
	status := openAIStreamErrorStatus(code, kind)
	retryable := code != "insufficient_quota" && kind != "insufficient_quota" && (status == 408 || status == 409 || status == 429 || status >= 500)
	data, _ := json.Marshal(selected)
	return payload.Details(data, status, &retryable)
}
