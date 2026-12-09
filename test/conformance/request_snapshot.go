//go:build conformance

package conformance

import (
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
)

func requestBodiesEqual(expected, actual RequestSnapshot) bool {
	if reflect.DeepEqual(expected.Body, actual.Body) {
		return true
	}
	path, _, _ := strings.Cut(actual.Path, "?")
	return actual.provider == "anthropic" && actual.Method == http.MethodPost && path == "/v1/messages" &&
		reflect.DeepEqual(anthropicComparisonBody(expected.Body), anthropicComparisonBody(actual.Body))
}

func anthropicComparisonBody(value any) any {
	body, ok := value.(map[string]any)
	if !ok {
		return value
	}
	body = maps.Clone(body)
	projectRequestObjects(body, "messages", func(message map[string]any) {
		projectRequestObjects(message, "content", func(block map[string]any) {
			switch {
			case message["role"] == "user" && block["type"] == "tool_result":
				parts, _ := block["content"].([]any)
				if len(parts) == 1 {
					part, _ := parts[0].(map[string]any)
					if text, ok := part["text"].(string); ok && len(part) == 2 && part["type"] == "text" {
						block["content"] = text
					}
				}
			case message["role"] == "assistant" && block["type"] == "web_search_tool_result":
				projectRequestObjects(block, "content", func(result map[string]any) {
					if result["type"] == "web_search_result" && result["page_age"] == nil {
						delete(result, "page_age")
					}
				})
			}
		})
	})
	return body
}

func projectRequestObjects(parent map[string]any, field string, project func(map[string]any)) {
	items, ok := parent[field].([]any)
	if !ok {
		return
	}
	out := slices.Clone(items)
	for i, item := range items {
		if object, ok := item.(map[string]any); ok {
			copy := maps.Clone(object)
			project(copy)
			out[i] = copy
		}
	}
	parent[field] = out
}
