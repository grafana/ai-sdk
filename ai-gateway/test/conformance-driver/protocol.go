package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type chatScenario string

const (
	chatTextStreamScenario                chatScenario = "chat-text-stream"
	chatUnaryIdentityScenario             chatScenario = "chat-unary-identity"
	chatWarningsScenario                  chatScenario = "chat-warnings"
	chatToolContinuationScenario          chatScenario = "chat-tool-continuation"
	chatToolStreamScenario                chatScenario = "chat-tool-stream"
	chatSemanticDefaultsScenario          chatScenario = "chat-semantic-defaults"
	chatStructuredScenario                chatScenario = "chat-structured"
	chatStructuredInvalidScenario         chatScenario = "chat-structured-invalid"
	chatReasoningScenario                 chatScenario = "chat-reasoning"
	chatParallelFallbackScenario          chatScenario = "chat-parallel-fallback"
	chatParallelFallbackAnthropicScenario chatScenario = "chat-parallel-fallback-anthropic"
)

type chatWarning struct {
	Type    string `json:"type"`
	Feature string `json:"feature"`
}

type chatIdentity struct {
	ID       string        `json:"id"`
	Model    string        `json:"model"`
	Created  int64         `json:"created"`
	Warnings []chatWarning `json:"warnings,omitempty"`
}

type chatTool struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatTurn struct {
	chatIdentity
	Text                 string         `json:"text"`
	Finishes             []string       `json:"finishes"`
	Usage                []int64        `json:"usage"`
	LastEmptyChoiceUsage *int64         `json:"lastEmptyChoiceUsage,omitempty"`
	Choices              int            `json:"choices"`
	Tools                []chatTool     `json:"tools"`
	Fragments            []string       `json:"fragments"`
	Chunks               []chatIdentity `json:"chunks"`
	Status               int            `json:"status,omitempty"`
	Done                 bool           `json:"done,omitempty"`
	Error                string         `json:"error,omitempty"`
	IterationError       bool           `json:"iterationError,omitempty"`
	Private              *bool          `json:"private,omitempty"`
}

type protocolCapture struct {
	Completed bool       `json:"completed"`
	Turns     []chatTurn `json:"turns"`
	Error     string     `json:"error,omitempty"`
}

const weatherTool = `,"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}]`
const responseSchema = `"schema":{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`

func runChatProtocol(ctx context.Context, in input) (protocolCapture, error) {
	result := protocolCapture{Turns: []chatTurn{}}
	client := openai.NewClient(option.WithBaseURL(in.BaseURL), option.WithAPIKey(in.Token), option.WithMaxRetries(0))
	makeBody := func(extra string) ([]byte, error) {
		base, err := json.Marshal(map[string]any{"model": in.Model, "messages": []any{map[string]any{"role": "user", "content": in.Prompt}}})
		if err != nil {
			return nil, err
		}
		return append(base[:len(base)-1], []byte(extra+"}")...), nil
	}
	makeParams := func(extra string) (openai.ChatCompletionNewParams, error) {
		var params openai.ChatCompletionNewParams
		body, err := makeBody(extra)
		if err != nil {
			return params, err
		}
		if err := json.Unmarshal(body, &params); err != nil {
			return params, fmt.Errorf("decode Chat params: %w", err)
		}
		return params, nil
	}
	unary := func(params openai.ChatCompletionNewParams) *openai.ChatCompletion {
		response, err := client.Chat.Completions.New(ctx, params)
		turn := chatTurn{Finishes: []string{}, Usage: []int64{}, Tools: []chatTool{}}
		if err != nil {
			turn.setError(err)
		} else {
			turn.chatIdentity = chatIdentity{ID: response.ID, Model: response.Model, Created: response.Created}
			if field, ok := response.JSON.ExtraFields["grafana"]; ok {
				if err := turn.readWarnings(field.Raw()); err != nil {
					turn.setError(err)
				}
			}
			turn.Choices = len(response.Choices)
			turn.Usage = append(turn.Usage, response.Usage.TotalTokens)
			if turn.Choices == 1 {
				choice := response.Choices[0]
				turn.Text = choice.Message.Content
				turn.Finishes = append(turn.Finishes, choice.FinishReason)
				for _, tool := range choice.Message.ToolCalls {
					turn.Tools = append(turn.Tools, chatTool{tool.ID, tool.Function.Name, tool.Function.Arguments})
				}
			}
		}
		result.Turns = append(result.Turns, turn)
		return response
	}
	stream := func(params openai.ChatCompletionNewParams) {
		cursor := client.Chat.Completions.NewStreaming(ctx, params)
		var acc openai.ChatCompletionAccumulator
		turn := chatTurn{Finishes: []string{}, Usage: []int64{}, Tools: []chatTool{}, Fragments: []string{}, Chunks: []chatIdentity{}}
		for cursor.Next() {
			chunk := cursor.Current()
			acc.AddChunk(chunk)
			identity := chatIdentity{ID: chunk.ID, Model: chunk.Model, Created: chunk.Created}
			if field, ok := chunk.JSON.ExtraFields["grafana"]; ok {
				if err := identity.readWarnings(field.Raw()); err != nil {
					turn.setError(err)
				}
			}
			turn.Chunks = append(turn.Chunks, identity)
			if len(chunk.Choices) == 0 {
				turn.LastEmptyChoiceUsage = &chunk.Usage.TotalTokens
				if chunk.JSON.Usage.Valid() {
					turn.Usage = append(turn.Usage, chunk.Usage.TotalTokens)
				}
			}
			for _, choice := range chunk.Choices {
				if choice.FinishReason != "" {
					turn.Finishes = append(turn.Finishes, choice.FinishReason)
				}
				for _, tool := range choice.Delta.ToolCalls {
					if tool.Function.Arguments != "" {
						turn.Fragments = append(turn.Fragments, tool.Function.Arguments)
					}
				}
			}
		}
		iterationErr := cursor.Err()
		turn.IterationError = iterationErr != nil
		if err := errors.Join(iterationErr, cursor.Close()); err != nil {
			turn.setError(err)
		}
		turn.Choices = len(acc.Choices)
		if turn.Choices == 1 {
			turn.Text = acc.Choices[0].Message.Content
			for _, tool := range acc.Choices[0].Message.ToolCalls {
				turn.Tools = append(turn.Tools, chatTool{tool.ID, tool.Function.Name, tool.Function.Arguments})
			}
		}
		result.Turns = append(result.Turns, turn)
	}
	continueTool := func(params openai.ChatCompletionNewParams, first *openai.ChatCompletion) error {
		if first == nil || len(first.Choices) != 1 || len(first.Choices[0].Message.ToolCalls) != 1 {
			return errors.New("expected one SDK tool call before continuation")
		}
		msg := first.Choices[0].Message
		params.Messages = append(params.Messages, msg.ToParam(), openai.ToolMessage("sunny", msg.ToolCalls[0].ID))
		unary(params)
		return nil
	}
	structured := func(strict string) string {
		return `,"response_format":{"type":"json_schema","json_schema":{"name":"answer",` + responseSchema + strict + `}}`
	}
	switch in.Scenario {
	case chatUnaryIdentityScenario, chatReasoningScenario:
		var extra string
		if in.Scenario == chatReasoningScenario {
			extra = `,"reasoning_effort":"high"`
		}
		params, err := makeParams(extra)
		if err != nil {
			return result, err
		}
		unary(params)
	case chatWarningsScenario, chatStructuredInvalidScenario:
		extra := `,"seed":7`
		if in.Scenario == chatStructuredInvalidScenario {
			extra = structured(`,"strict":true`)
		}
		params, err := makeParams(extra)
		if err != nil {
			return result, err
		}
		unary(params)
		stream(params)
	case chatToolContinuationScenario, chatToolStreamScenario:
		params, err := makeParams(weatherTool)
		if err != nil {
			return result, err
		}
		if in.Scenario == chatToolContinuationScenario {
			if err := continueTool(params, unary(params)); err != nil {
				result.Error = err.Error()
				return result, nil
			}
		} else {
			params.StreamOptions.IncludeUsage = openai.Bool(true)
			stream(params)
		}
	case chatSemanticDefaultsScenario:
		for _, streaming := range []bool{false, true} {
			for _, strict := range []string{"null", "false", "true"} {
				for _, store := range []string{"null", "false"} {
					tools := strings.TrimSuffix(weatherTool, "}}]") + `,"strict":` + strict + `}}]`
					body, err := makeBody(fmt.Sprintf(`,"stream":%t,"store":%s%s`, streaming, store, tools))
					if err != nil {
						return result, err
					}
					turn, err := rawChat(ctx, in, body)
					if err != nil {
						return result, err
					}
					result.Turns = append(result.Turns, turn)
				}
			}
		}
		params, err := makeParams(`,"store":true`)
		if err != nil {
			return result, err
		}
		unary(params)
	case chatStructuredScenario:
		for _, strict := range []string{"", `,"strict":false`, `,"strict":true`} {
			params, err := makeParams(structured(strict))
			if err != nil {
				return result, err
			}
			unary(params)
		}
	case chatParallelFallbackScenario, chatParallelFallbackAnthropicScenario:
		anthropic := in.Scenario == chatParallelFallbackAnthropicScenario
		if anthropic {
			plain, err := makeParams("")
			if err != nil {
				return result, err
			}
			unary(plain)
			plain.StreamOptions.IncludeUsage = openai.Bool(true)
			stream(plain)
		}
		tools := weatherTool
		if !anthropic {
			tools = `,"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}]`
		}
		params, err := makeParams(tools + `,"parallel_tool_calls":false`)
		if err != nil {
			return result, err
		}
		first := unary(params)
		if anthropic {
			if err := continueTool(params, first); err != nil {
				result.Error = err.Error()
				return result, nil
			}
			params.StreamOptions.IncludeUsage = openai.Bool(true)
		}
		stream(params)
	default:
		return result, fmt.Errorf("unknown OpenAI Go scenario %q", in.Scenario)
	}
	result.Completed = true
	return result, nil
}

func rawChat(ctx context.Context, in input, body []byte) (chatTurn, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, in.BaseURL+"chat/completions", strings.NewReader(string(body)))
	if err != nil {
		return chatTurn{}, err
	}
	req.Header.Set("Authorization", "Bearer "+in.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return chatTurn{}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(res.Body, 64*1024+1))
	if err := errors.Join(readErr, res.Body.Close()); err != nil {
		return chatTurn{}, err
	}
	if len(data) > 64*1024 {
		return chatTurn{}, errors.New("raw Chat reply exceeded size limit")
	}
	return chatTurn{Status: res.StatusCode, Done: strings.Contains(string(data), "[DONE]")}, nil
}

func (turn *chatTurn) setError(err error) {
	turn.Error = err.Error()
	var api *openai.Error
	if errors.As(err, &api) {
		turn.Status = api.StatusCode
	}
}

func (identity *chatIdentity) readWarnings(raw string) error {
	var ext struct {
		Warnings []chatWarning `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(raw), &ext); err != nil {
		return fmt.Errorf("decode SDK grafana extension: %w", err)
	}
	identity.Warnings = ext.Warnings
	return nil
}
