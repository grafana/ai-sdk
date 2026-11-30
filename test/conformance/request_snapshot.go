//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/grafana/ai-sdk/provider"
)

type jsonToolResultObjects map[string]map[string]any

type requestSnapshotModel struct {
	provider.LanguageModel
	requests func() []RequestSnapshot
	results  map[int]jsonToolResultObjects
}

func (m *requestSnapshotModel) DoStream(ctx context.Context, opts provider.CallOptions) (*provider.StreamResult, error) {
	proven := jsonToolResults(opts.Prompt)
	before := len(m.requests())
	result, err := m.LanguageModel.DoStream(ctx, opts)
	if len(proven) > 0 && len(m.requests()) == before+1 {
		m.results[before] = proven
	}
	return result, err
}

func (m *requestSnapshotModel) snapshots() []RequestSnapshot {
	snapshots := m.requests()
	for i := range snapshots {
		snapshots[i].jsonResults = m.results[i]
	}
	return snapshots
}

func jsonToolResults(messages []provider.Message) jsonToolResultObjects {
	results := make(jsonToolResultObjects)
	for _, message := range messages {
		for _, part := range message.Content {
			if part.Type != provider.ContentPartTypeToolResult {
				continue
			}
			for _, namespace := range []string{"openai", "azure"} {
				options, _, err := provider.ResolveOption[map[string]json.RawMessage](part.ProviderOptions, namespace)
				_, grouped := options["parallelToolCall"]
				if err != nil || grouped {
					return nil
				}
			}
			if part.ToolCallID == "" {
				continue
			}
			_, seen := results[part.ToolCallID]
			results[part.ToolCallID] = nil
			if !seen && message.Role == provider.RoleTool && !part.ProviderExecuted && part.Output != nil && part.Output.Type == provider.ToolOutputJSON {
				var object map[string]any
				if decodeRequestJSON(part.Output.JSON, &object) == nil {
					results[part.ToolCallID] = object
				}
			}
		}
	}
	return results
}

func requestBodiesEqual(expected, actual RequestSnapshot) bool {
	return reflect.DeepEqual(
		comparableRequestBody(actual.provider, expected, actual.jsonResults),
		comparableRequestBody(actual.provider, actual, actual.jsonResults),
	)
}

func comparableRequestBody(providerName string, snapshot RequestSnapshot, jsonResults jsonToolResultObjects) any {
	body, ok := snapshot.Body.(map[string]any)
	if !ok || snapshot.Method != http.MethodPost {
		return snapshot.Body
	}
	path, _, _ := strings.Cut(snapshot.Path, "?")
	switch {
	case providerName == "anthropic" && path == "/v1/messages":
		body = cloneRequestJSON(body).(map[string]any)
		sortRequestTools(body, providerName)
		normalizeAnthropicResults(body, jsonResults)
	case providerName == "openai" && path == "/v1/responses":
		body = cloneRequestJSON(body).(map[string]any)
		sortRequestTools(body, providerName)
		outputs := make([]map[string]any, 0)
		for item := range requestObjects(body["input"]) {
			if item["type"] == "function_call_output" {
				outputs = append(outputs, item)
			}
		}
		normalizeJSONToolTexts(outputs, "output", "call_id", jsonResults)
	case providerName == "openai-compatible" && path == "/v1/chat/completions":
		body = cloneRequestJSON(body).(map[string]any)
		sortRequestTools(body, providerName)
	case providerName == "bedrock" && isConversePath(path):
		body = cloneRequestJSON(body).(map[string]any)
		toolConfig, _ := body["toolConfig"].(map[string]any)
		sortRequestTools(toolConfig, providerName)
	}
	return body
}

func isConversePath(path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) == 4 && parts[0] == "" && parts[1] == "model" && parts[2] != "" &&
		(parts[3] == "converse" || parts[3] == "converse-stream")
}

func normalizeAnthropicResults(body map[string]any, jsonResults jsonToolResultObjects) {
	var outputs []map[string]any
	for message := range requestObjects(body["messages"]) {
		for block := range requestObjects(message["content"]) {
			switch {
			case message["role"] == "user" && block["type"] == "tool_result":
				if text, ok := bareTextBlock(block["content"]); ok {
					block["content"] = text
				}
				outputs = append(outputs, block)
			case message["role"] == "assistant" && block["type"] == "web_search_tool_result":
				for result := range requestObjects(block["content"]) {
					if result["type"] == "web_search_result" && result["page_age"] == nil {
						delete(result, "page_age")
					}
				}
			}
		}
	}
	normalizeJSONToolTexts(outputs, "content", "tool_use_id", jsonResults)
}

func bareTextBlock(value any) (string, bool) {
	blocks, ok := value.([]any)
	if !ok || len(blocks) != 1 {
		return "", false
	}
	block, ok := blocks[0].(map[string]any)
	if !ok || block["type"] != "text" || len(block) != 2 {
		return "", false
	}
	text, ok := block["text"].(string)
	return text, ok
}

func normalizeJSONToolTexts(items []map[string]any, valueField, callIDField string, jsonResults jsonToolResultObjects) {
	if len(jsonResults) == 0 {
		return
	}
	counts := make(map[string]int)
	for _, item := range items {
		callID, _ := item[callIDField].(string)
		counts[callID]++
	}
	for _, item := range items {
		text, ok := item[valueField].(string)
		callID, _ := item[callIDField].(string)
		proven := jsonResults[callID]
		if !ok || proven == nil || counts[callID] != 1 {
			continue
		}
		var decoded map[string]any
		if decodeRequestJSON([]byte(text), &decoded) == nil && reflect.DeepEqual(decoded, proven) {
			if canonical, err := json.Marshal(proven); err == nil {
				item[valueField] = string(canonical)
			}
		}
	}
}

func sortRequestTools(envelope map[string]any, providerName string) {
	tools, _ := envelope["tools"].([]any)
	if len(tools) < 2 {
		return
	}
	keys := make(map[string]bool, len(tools))
	for _, tool := range tools {
		key := requestToolKey(tool, providerName)
		if key == "" || (providerName == "anthropic" && keys[key]) {
			return
		}
		keys[key] = true
	}
	sort.SliceStable(tools, func(i, j int) bool {
		return requestToolKey(tools[i], providerName) < requestToolKey(tools[j], providerName)
	})
}

func requestToolKey(value any, providerName string) string {
	tool, _ := value.(map[string]any)
	kind, _ := tool["type"].(string)
	switch providerName {
	case "anthropic":
		if _, cacheBreakpoint := tool["cache_control"]; cacheBreakpoint {
			return ""
		}
		if _, hasType := tool["type"]; !hasType {
			if _, hasSchema := tool["input_schema"].(map[string]any); !hasSchema {
				return ""
			}
		} else {
			switch kind {
			case "code_execution_20250825", "code_execution_20260120",
				"tool_search_tool_bm25_20251119", "tool_search_tool_regex_20251119",
				"web_fetch_20260209", "web_search_20250305":
			default:
				return ""
			}
		}
	case "bedrock":
		tool, _ = tool["toolSpec"].(map[string]any)
	case "openai-compatible":
		if kind != "function" {
			return ""
		}
		tool, _ = tool["function"].(map[string]any)
	case "openai":
		switch kind {
		case "mcp":
			label, _ := tool["server_label"].(string)
			if label != "" {
				return label + "\x00" + kind
			}
			return ""
		case "function", "custom", "namespace":
		case "apply_patch", "code_interpreter", "computer", "file_search", "image_generation", "local_shell", "programmatic_tool_calling", "shell", "tool_search", "web_search", "web_search_preview":
			return "\x00" + kind
		default:
			return ""
		}
	}
	name, _ := tool["name"].(string)
	if name == "" || providerName == "anthropic" {
		return name
	}
	return name + "\x00" + kind
}

func requestObjects(value any) func(func(map[string]any) bool) {
	return func(yield func(map[string]any) bool) {
		items, _ := value.([]any)
		for _, item := range items {
			if object, ok := item.(map[string]any); ok && !yield(object) {
				return
			}
		}
	}
}

func cloneRequestJSON(value any) any {
	switch v := value.(type) {
	case map[string]any:
		copy := make(map[string]any, len(v))
		for key, item := range v {
			copy[key] = cloneRequestJSON(item)
		}
		return copy
	case []any:
		copy := make([]any, len(v))
		for i, item := range v {
			copy[i] = cloneRequestJSON(item)
		}
		return copy
	default:
		return value
	}
}
