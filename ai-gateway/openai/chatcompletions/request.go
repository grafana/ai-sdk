package chatcompletions

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"

	"github.com/grafana/ai-sdk/provider"
	"github.com/grafana/ai-sdk/schema"
)

type role string
type kind string

const (
	roleSystem    role = "system"
	roleDeveloper role = "developer"
	roleUser      role = "user"
	roleAssistant role = "assistant"
	roleTool      role = "tool"
	kindFunction  kind = "function"
	kindText      kind = "text"
	kindJSON      kind = "json_object"
	kindSchema    kind = "json_schema"
)

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var errRequest = errors.New("chat completions: invalid request")

type request struct {
	Model               string                    `json:"model"`
	Messages            []message                 `json:"messages"`
	Stream              *bool                     `json:"stream"`
	N                   *int                      `json:"n"`
	Store               *bool                     `json:"store"`
	Temperature         *float64                  `json:"temperature"`
	TopP                *float64                  `json:"top_p"`
	FrequencyPenalty    *float64                  `json:"frequency_penalty"`
	PresencePenalty     *float64                  `json:"presence_penalty"`
	Seed                *int                      `json:"seed"`
	MaxTokens           *int                      `json:"max_tokens"`
	MaxCompletionTokens *int                      `json:"max_completion_tokens"`
	Stop                json.RawMessage           `json:"stop"`
	Tools               []tool                    `json:"tools"`
	ToolChoice          json.RawMessage           `json:"tool_choice"`
	Parallel            *bool                     `json:"parallel_tool_calls"`
	Reasoning           *provider.ReasoningEffort `json:"reasoning_effort"`
	ResponseFormat      *responseFormat           `json:"response_format"`
	StreamOptions       *struct {
		IncludeUsage *bool `json:"include_usage"`
	} `json:"stream_options"`
}
type message struct {
	Role       role            `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []toolCall      `json:"tool_calls"`
	ToolCallID *string         `json:"tool_call_id"`
}
type function struct {
	Name        string          `json:"name"`
	Description *string         `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict"`
}
type tool struct {
	Type     kind     `json:"type"`
	Function function `json:"function"`
}
type callFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type toolCall struct {
	ID       string       `json:"id"`
	Type     kind         `json:"type"`
	Function callFunction `json:"function"`
}
type responseFormat struct {
	Type       kind `json:"type"`
	JSONSchema *struct {
		Name        string          `json:"name"`
		Description *string         `json:"description"`
		Schema      json.RawMessage `json:"schema"`
		Strict      *bool           `json:"strict"`
	} `json:"json_schema"`
}
type mappedRequest struct {
	request
	options        provider.CallOptions
	validator      *schema.CompiledSchema
	toolValidators map[string]*schema.CompiledSchema
	jsonOutput     bool
	strictOutput   bool
}

func decodeChatJSON(data []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return errRequest
	}
	if _, err := d.Token(); err != io.EOF {
		return errRequest
	}
	return nil
}

func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
func boolValue(v *bool) bool { return v != nil && *v }
func ptr[T any](v T) *T      { return &v }

func mapRequest(data []byte) (mappedRequest, error) {
	var r mappedRequest
	if decodeChatJSON(data, &r.request) != nil || len(r.Model) == 0 || len(r.Model) > 256 || len(r.Messages) == 0 || len(r.Messages) > 1024 || len(r.Tools) > 128 {
		return r, errRequest
	}
	if (r.N != nil && *r.N != 1) || boolValue(r.Store) || (r.StreamOptions != nil && !boolValue(r.Stream)) {
		return r, errRequest
	}
	if r.MaxTokens != nil && r.MaxCompletionTokens != nil {
		return r, errRequest
	}
	maxTokens := r.MaxCompletionTokens
	if maxTokens == nil {
		maxTokens = r.MaxTokens
	}
	if maxTokens != nil && (*maxTokens <= 0 || *maxTokens > 2147483647) {
		return r, errRequest
	}
	for _, v := range []struct {
		value     *float64
		low, high float64
	}{{r.Temperature, 0, 2}, {r.TopP, 0, 1}, {r.FrequencyPenalty, -2, 2}, {r.PresencePenalty, -2, 2}} {
		if v.value != nil && (*v.value < v.low || *v.value > v.high) {
			return r, errRequest
		}
	}
	r.options = provider.CallOptions{MaxOutputTokens: maxTokens, Temperature: r.Temperature, TopP: r.TopP, FrequencyPenalty: r.FrequencyPenalty, PresencePenalty: r.PresencePenalty, Seed: r.Seed}
	if r.Reasoning != nil {
		switch *r.Reasoning {
		case provider.ReasoningNone, provider.ReasoningMinimal, provider.ReasoningLow, provider.ReasoningMedium, provider.ReasoningHigh, provider.ReasoningXHigh:
			r.options.Reasoning = *r.Reasoning
		default:
			return r, errRequest
		}
	}
	if present(r.Stop) {
		var single string
		if json.Unmarshal(r.Stop, &single) == nil {
			r.options.StopSequences = []string{single}
		} else {
			var list []*string
			if json.Unmarshal(r.Stop, &list) != nil || len(list) == 0 || len(list) > 4 {
				return r, errRequest
			}
			for _, stop := range list {
				if stop == nil {
					return r, errRequest
				}
				r.options.StopSequences = append(r.options.StopSequences, *stop)
			}
		}
	}
	pending := map[string]string{}
	used := map[string]bool{}
	seenNonSystem := false
	for _, m := range r.Messages {
		if m.Role == roleDeveloper {
			m.Role = roleSystem
		}
		if m.Role == roleSystem && seenNonSystem {
			return r, errRequest
		}
		if m.Role != roleSystem {
			seenNonSystem = true
		}
		if m.Role != roleTool && len(pending) > 0 {
			return r, errRequest
		}
		if m.Role != roleAssistant && len(m.ToolCalls) > 0 || m.Role != roleTool && m.ToolCallID != nil {
			return r, errRequest
		}
		p := provider.Message{Role: provider.Role(m.Role)}
		switch m.Role {
		case roleSystem, roleUser, roleAssistant:
			if present(m.Content) {
				var text string
				if json.Unmarshal(m.Content, &text) == nil {
					p.Content = []provider.ContentPart{provider.TextPart(text)}
				} else {
					var parts []struct {
						Type kind    `json:"type"`
						Text *string `json:"text"`
					}
					if decodeChatJSON(m.Content, &parts) != nil || len(parts) > 1024 {
						return r, errRequest
					}
					for _, part := range parts {
						if part.Type != kindText || part.Text == nil {
							return r, errRequest
						}
						p.Content = append(p.Content, provider.TextPart(*part.Text))
					}
				}
			} else if m.Role != roleAssistant || len(m.ToolCalls) == 0 {
				return r, errRequest
			}
			if len(m.ToolCalls) > 128 {
				return r, errRequest
			}
			for _, call := range m.ToolCalls {
				if call.Type != kindFunction || len(call.ID) == 0 || len(call.ID) > 256 || used[call.ID] || !namePattern.MatchString(call.Function.Name) || !jsonObject([]byte(call.Function.Arguments)) {
					return r, errRequest
				}
				used[call.ID] = true
				pending[call.ID] = call.Function.Name
				p.Content = append(p.Content, provider.ToolCallPart(call.ID, call.Function.Name, json.RawMessage(call.Function.Arguments)))
			}
		case roleTool:
			if m.ToolCallID == nil || pending[*m.ToolCallID] == "" {
				return r, errRequest
			}
			var text string
			if !present(m.Content) {
				return r, errRequest
			}
			if json.Unmarshal(m.Content, &text) != nil {
				var parts []struct {
					Type kind    `json:"type"`
					Text *string `json:"text"`
				}
				if decodeChatJSON(m.Content, &parts) != nil || len(parts) > 1024 {
					return r, errRequest
				}
				for _, part := range parts {
					if part.Type != kindText || part.Text == nil {
						return r, errRequest
					}
					text += *part.Text
				}
			}
			p.Content = []provider.ContentPart{provider.ToolResultPart(*m.ToolCallID, pending[*m.ToolCallID], &provider.ToolResultOutput{Type: provider.ToolOutputText, Text: text})}
			delete(pending, *m.ToolCallID)
		default:
			return r, errRequest
		}
		r.options.Prompt = append(r.options.Prompt, p)
	}
	if len(pending) > 0 || !hasContent(r.options.Prompt) {
		return r, errRequest
	}
	r.toolValidators = map[string]*schema.CompiledSchema{}
	for _, t := range r.Tools {
		f := t.Function
		if t.Type != kindFunction || !namePattern.MatchString(f.Name) || r.toolValidators[f.Name] != nil {
			return r, errRequest
		}
		if len(f.Parameters) == 0 {
			f.Parameters = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
		}
		compiled, err := compileSchema(f.Parameters)
		if err != nil {
			return r, errRequest
		}
		r.toolValidators[f.Name] = compiled
		description := ""
		if f.Description != nil {
			description = *f.Description
		}
		r.options.Tools = append(r.options.Tools, provider.Tool{Type: provider.ToolTypeFunction, Name: f.Name, Description: description, InputSchema: f.Parameters, Strict: ptr(boolValue(f.Strict))})
	}
	if present(r.ToolChoice) {
		var choice provider.ToolChoiceType
		if json.Unmarshal(r.ToolChoice, &choice) == nil {
			switch choice {
			case provider.ToolChoiceAuto, provider.ToolChoiceNone, provider.ToolChoiceRequired:
				r.options.ToolChoice = &provider.ToolChoice{Type: choice}
			default:
				return r, errRequest
			}
		} else {
			var named struct {
				Type     kind `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			}
			if decodeChatJSON(r.ToolChoice, &named) != nil || named.Type != kindFunction || r.toolValidators[named.Function.Name] == nil {
				return r, errRequest
			}
			r.options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceTool, ToolName: named.Function.Name}
		}
	} else if len(r.Tools) > 0 {
		r.options.ToolChoice = &provider.ToolChoice{Type: provider.ToolChoiceAuto}
	}
	if r.options.ToolChoice != nil && r.options.ToolChoice.Type == provider.ToolChoiceRequired && len(r.Tools) == 0 {
		return r, errRequest
	}
	if r.ResponseFormat != nil {
		f := r.ResponseFormat
		switch f.Type {
		case kindText, kindJSON:
			if f.JSONSchema != nil {
				return r, errRequest
			}
			r.jsonOutput = f.Type == kindJSON
		case kindSchema:
			if f.JSONSchema == nil || !namePattern.MatchString(f.JSONSchema.Name) {
				return r, errRequest
			}
			var err error
			r.validator, err = compileSchema(f.JSONSchema.Schema)
			if err != nil {
				return r, errRequest
			}
			r.jsonOutput = true
			r.strictOutput = boolValue(f.JSONSchema.Strict)
		default:
			return r, errRequest
		}
		if r.jsonOutput {
			r.options.ResponseFormat = &provider.ResponseFormat{Type: provider.ResponseFormatJSON}
			if f.JSONSchema != nil {
				r.options.ResponseFormat.Name = ptr(f.JSONSchema.Name)
				r.options.ResponseFormat.Schema = f.JSONSchema.Schema
				if f.JSONSchema.Description != nil {
					r.options.ResponseFormat.Description = *f.JSONSchema.Description
				}
			}
		}
	}
	return r, nil
}

func jsonObject(raw []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

func hasContent(prompt []provider.Message) bool {
	for _, m := range prompt {
		for _, part := range m.Content {
			if part.Type != provider.ContentPartTypeText || part.Text != "" {
				return true
			}
		}
	}
	return false
}
