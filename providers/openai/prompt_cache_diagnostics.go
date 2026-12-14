package openai

import (
	"encoding/json"

	"github.com/openai/openai-go/v3/responses"
)

func responsePromptCacheDiagnostics(resp *responses.Response) map[string]json.RawMessage {
	raw := resp.JSON.PromptCacheDiagnostics.Raw()
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil || fields == nil {
		return nil
	}
	var kind *string
	if json.Unmarshal(fields["type"], &kind) != nil || kind == nil {
		return nil
	}
	result := map[string]json.RawMessage{"type": fields["type"]}
	for _, key := range []string{"reason", "cache_missed_tokens", "comparison_reusable_tokens"} {
		value, ok := fields[key]
		if !ok {
			continue
		}
		if key == "reason" {
			var reason *string
			if json.Unmarshal(value, &reason) != nil {
				return nil
			}
		} else {
			var tokens *float64
			if json.Unmarshal(value, &tokens) != nil {
				return nil
			}
		}
		result[key] = value
	}
	return result
}
