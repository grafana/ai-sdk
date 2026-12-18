package openaicompatible

import "encoding/json"

func marshalWithExtra(value any, extra map[string]json.RawMessage, protectedKey string) ([]byte, error) {
	base, err := json.Marshal(value)
	if err != nil || len(extra) == 0 {
		return base, err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(base, &fields); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if protectedKey == "" || k != protectedKey {
			fields[k] = v
		}
	}
	return json.Marshal(fields)
}

type chatMessage struct {
	Role             string                     `json:"role"`
	Content          any                        `json:"content,omitempty"`
	ReasoningContent string                     `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall             `json:"tool_calls,omitempty"`
	ToolCallID       string                     `json:"tool_call_id,omitempty"`
	ExtraFields      map[string]json.RawMessage `json:"-"`
}

func (m chatMessage) MarshalJSON() ([]byte, error) {
	type alias chatMessage
	return marshalWithExtra(alias(m), m.ExtraFields, "")
}

type chatContentPart struct {
	Type        string                     `json:"type"`
	Text        *string                    `json:"text,omitempty"`
	ImageURL    *mediaURLPart              `json:"image_url,omitempty"`
	VideoURL    *mediaURLPart              `json:"video_url,omitempty"`
	InputAudio  *inputAudioPart            `json:"input_audio,omitempty"`
	File        *filePart                  `json:"file,omitempty"`
	ExtraFields map[string]json.RawMessage `json:"-"`
}

func (p chatContentPart) MarshalJSON() ([]byte, error) {
	type alias chatContentPart
	return marshalWithExtra(alias(p), p.ExtraFields, "")
}

type mediaURLPart struct {
	URL string `json:"url"`
}

type inputAudioPart struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type filePart struct {
	Filename *string `json:"filename,omitempty"`
	FileData string  `json:"file_data,omitempty"`
	FileID   *string `json:"file_id,omitempty"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

type chatToolCall struct {
	ID           string                     `json:"id"`
	Type         string                     `json:"type"`
	Function     toolCallFunction           `json:"function"`
	ExtraContent *extraContent              `json:"extra_content,omitempty"`
	ExtraFields  map[string]json.RawMessage `json:"-"`
}

func (tc chatToolCall) MarshalJSON() ([]byte, error) {
	type alias chatToolCall
	protectedKey := ""
	if tc.ExtraContent != nil {
		protectedKey = "extra_content"
	}
	return marshalWithExtra(alias(tc), tc.ExtraFields, protectedKey)
}

type toolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type extraContent struct {
	Google *googleExtraContent `json:"google,omitempty"`
}

type googleExtraContent struct {
	ThoughtSignature string `json:"thought_signature,omitempty"`
}

type responseFormat struct {
	Type       string            `json:"type"`
	JSONSchema *jsonSchemaFormat `json:"json_schema,omitempty"`
}

type jsonSchemaFormat struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema"`
	Strict      bool            `json:"strict"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatCompletionResponse struct {
	ID      string              `json:"id"`
	Created *int64              `json:"created"`
	Model   string              `json:"model"`
	Choices []*chatChoice       `json:"choices"`
	Usage   *openAIUsage        `json:"usage,omitempty"`
	Error   *openAIErrorPayload `json:"error,omitempty"`
}

type chatChoice struct {
	Message      chatResponseMessage `json:"message"`
	Delta        chatDeltaMessage    `json:"delta"`
	FinishReason *string             `json:"finish_reason"`
}

type chatResponseMessage struct {
	Role             string               `json:"role"`
	Content          chatResponseContent  `json:"content"`
	ReasoningContent chatReasoningContent `json:"reasoning_content"`
	Reasoning        string               `json:"reasoning"`
	Refusal          refusalText          `json:"refusal"`
	ToolCalls        []chatToolCall       `json:"tool_calls"`
}

type chatDeltaMessage struct {
	Role             string               `json:"role"`
	Content          chatResponseContent  `json:"content"`
	ReasoningContent chatReasoningContent `json:"reasoning_content"`
	Reasoning        string               `json:"reasoning"`
	Refusal          refusalText          `json:"refusal"`
	ToolCalls        []chatToolCallDelta  `json:"tool_calls"`
}

// refusalText is the text a model sends instead of content when it refuses to
// answer. Some compatible servers send non-string values, such as false, which
// decode as no refusal rather than failing the response.
type refusalText string

func (r *refusalText) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*r = refusalText(text)
	}
	return nil
}

type chatToolCallDelta struct {
	Index        *int               `json:"index"`
	ID           *string            `json:"id"`
	Type         string             `json:"type"`
	Function     *toolCallDeltaFunc `json:"function"`
	ExtraContent *extraContent      `json:"extra_content,omitempty"`
}

type toolCallDeltaFunc struct {
	Name      *string `json:"name"`
	Arguments *string `json:"arguments"`
}

type openAIUsage struct {
	Raw                     json.RawMessage          `json:"-"`
	PromptTokens            *int                     `json:"prompt_tokens,omitempty"`
	CompletionTokens        *int                     `json:"completion_tokens,omitempty"`
	TotalTokens             *int                     `json:"total_tokens,omitempty"`
	PromptTokensDetails     *promptTokensDetails     `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *completionTokensDetails `json:"completion_tokens_details,omitempty"`
}

func (u *openAIUsage) UnmarshalJSON(data []byte) error {
	type alias openAIUsage
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*u = openAIUsage(decoded)
	u.Raw = json.RawMessage(append([]byte(nil), data...))
	return nil
}

type promptTokensDetails struct {
	CachedTokens     *int `json:"cached_tokens,omitempty"`
	CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
}

type completionTokensDetails struct {
	ReasoningTokens          *int `json:"reasoning_tokens,omitempty"`
	AcceptedPredictionTokens *int `json:"accepted_prediction_tokens,omitempty"`
	RejectedPredictionTokens *int `json:"rejected_prediction_tokens,omitempty"`
}

type openAIErrorResponse struct {
	Error openAIErrorPayload `json:"error"`
}

type openAIErrorPayload struct {
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
	Param   string `json:"param,omitempty"`
	Code    any    `json:"code,omitempty"`
}
