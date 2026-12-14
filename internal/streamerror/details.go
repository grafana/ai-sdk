package streamerror

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

type Payload struct {
	Message *string         `json:"message"`
	Type    *string         `json:"type"`
	Code    json.RawMessage `json:"code"`
}

func (p Payload) Valid() bool {
	return p.Message != nil && ValidCode(p.Code)
}

func ValidCode(code json.RawMessage) bool {
	if len(code) == 0 || string(code) == "null" {
		return true
	}
	switch code[0] {
	case '"', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return json.Valid(code)
	default:
		return false
	}
}

func (p Payload) Details(data json.RawMessage, status int, retryable *bool) *provider.StreamErrorDetails {
	message := *p.Message
	inferred := messageStatus(message)
	if status == 0 {
		status = codeStatus(p.Code)
		if status == 0 {
			status = inferred
		}
	}
	canRetry := inferred != 0 || status == 408 || status == 409 || status == 429 || status >= 500
	if retryable != nil {
		canRetry = *retryable
	}
	code := p.Code
	if string(code) == "null" {
		code = nil
	}
	return &provider.StreamErrorDetails{
		Origin: provider.StreamErrorProvider, Message: message, Type: p.Type, Code: code,
		StatusCode: status, IsRetryable: canRetry, Data: data,
	}
}

func SelectFields(fields map[string]json.RawMessage, keys ...string) map[string]json.RawMessage {
	selected := make(map[string]json.RawMessage, len(keys))
	for _, key := range keys {
		if value, exists := fields[key]; exists {
			selected[key] = value
		}
	}
	return selected
}

func codeStatus(code json.RawMessage) int {
	if len(code) == 0 {
		return 0
	}
	if code[0] == '"' {
		var s string
		if json.Unmarshal(code, &s) != nil || len(s) != 3 || strings.Trim(s, "0123456789") != "" {
			return 0
		}
		code = json.RawMessage(s)
	}
	v, err := strconv.ParseFloat(string(code), 64)
	if err == nil && v >= 400 && v <= 599 && v == float64(int(v)) {
		return int(v)
	}
	return 0
}

func messageStatus(message string) int {
	switch strings.ToLower(strings.TrimSpace(message)) {
	case "overloaded", "overloaded error", "model overloaded", "service unavailable":
		return 503
	case "internal server error":
		return 500
	default:
		return 0
	}
}
